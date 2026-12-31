# SPDX-License-Identifier: AGPL-3.0-only
# Reads the list of packages of a project and answers with one flat list. It runs
# in the locked container, without a network, and starts nothing of the project.
# Arguments: the kind of the list, uv, the file for the answer, and the extras
# and groups that are wanted.
import json
import os
import re
import subprocess
import sys
import tomllib

PYPI = re.compile(r"^https://pypi\.org/(simple|pypi)/?$|^https://files\.pythonhosted\.org/")
NAME = re.compile(r"^\s*([A-Za-z0-9][A-Za-z0-9._-]*)\s*(\[[^\]]*\])?\s*")
LIMIT = 4 << 20
kind, uv, to, wanted = sys.argv[1], sys.argv[2], sys.argv[3], sys.argv[4:]
answer = {"list": "", "constraints": "", "pinned": [], "outside": [], "requires": "", "options": []}


def end(reason=""):
    if reason:
        answer["reason"] = reason
    with open(to, "w", encoding="utf-8") as f:
        json.dump(answer, f)
    sys.exit(0)


def normal(name):
    return re.sub(r"[-_.]+", "-", name).lower()


def outside(name):
    if name not in answer["outside"]:
        answer["outside"].append(name)


def toml(name):
    try:
        with open(name, "rb") as f:
            return tomllib.load(f)
    except (OSError, ValueError, RecursionError) as e:
        end(f"{name} cannot be read: {e}")


def table(value):
    return value if isinstance(value, dict) else {}


def rows(value):
    return [v for v in value if isinstance(v, dict)] if isinstance(value, list) else []


def text(value):
    return value if isinstance(value, str) else ""


def choose(extras, groups):
    """Turns the wanted names into options of uv."""
    extras, groups, out = {normal(e): e for e in extras}, {normal(g): g for g in groups}, []
    for name in wanted:
        if normal(name) in extras:
            out += ["--extra", extras[normal(name)]]
        elif normal(name) in groups:
            out += ["--group", groups[normal(name)]]
        else:
            end(f"the project has no extra or group named {name}")
    return out


def requirements(name, into, seen, constraint=False):
    """Follows the files that a list names, and leaves out options that change nothing here."""
    at = os.path.normpath(name)
    if os.path.isabs(at) or at.startswith(".."):
        end(f"{name} is outside the project")
    if at in seen or len(seen) > 50:
        return
    seen.add(at)
    try:
        with open(at, encoding="utf-8-sig") as f:
            data = f.read(LIMIT + 1)
    except UnicodeDecodeError:
        end(f"{at} is not saved as UTF-8; save it again as UTF-8")
    except (OSError, ValueError):
        end(f"{at} cannot be read")
    if len(data) > LIMIT:
        end(f"{at} is too long")
    data = re.sub(r"\\\r?\n", " ", data)
    for line in data.splitlines():
        line = re.sub(r"(^|\s)#.*$", "", line).strip()
        if not line:
            continue
        option = re.match(r"^(--?[A-Za-z][A-Za-z-]*)(?:\s*=\s*|\s+|$)(.*)$", line)
        if option is None and re.match(r"^-[rcief]\S", line):
            option = re.match(r"^(-[rcief])(.*)$", line)
        if option:
            key, value = option[1], option[2].strip().strip("'\"")
            if key in ("-r", "--requirement", "-c", "--constraint"):
                below = os.path.join(os.path.dirname(at), value)
                if key in ("-c", "--constraint") and not constraint:
                    requirements(below, limits, seen, True)
                else:
                    requirements(below, into, seen, constraint)
            elif key in ("-i", "--index-url", "--extra-index-url", "-f", "--find-links"):
                if not PYPI.match(value):
                    outside(re.sub(r"^[a-z]+://([^@/]*@)?", "", value).split("/")[0] or value)
            elif key in ("-e", "--editable"):
                outside(value)
            elif key == "--pre":
                answer["options"] = ["--prerelease=allow"]
            continue
        m = NAME.match(line)
        rest = line[m.end():] if m else ""
        if m is None or rest.startswith(("@", "/", ":", "+", "\\")) or re.search(r"\.(whl|zip|tar\.gz|tgz)(\s|$|;)", line.split("--hash")[0]):
            outside(m[1] if m and rest.startswith("@") else line.split()[0])
            continue
        if re.match(r"^===?\s*[^*,\s]+\s*($|;|--)", rest) and not constraint:
            answer["pinned"].append(normal(m[1]))
        into.append(line)


if kind == "requirements.txt":
    if wanted:
        end("only a project with uv.lock or pylock.toml has extras and groups")
    lines, limits = [], []
    requirements(kind, lines, set())
    answer["list"], answer["constraints"] = "\n".join(lines) + "\n", "\n".join(limits)
    if limits:
        answer["constraints"] += "\n"
    end()

if kind == "pylock.toml":
    lock = toml(kind)
    answer["requires"] = text(lock.get("requires-python"))
    answer["options"] = choose([text(v) for v in lock.get("extras", [])], [text(v) for v in lock.get("dependency-groups", [])])
    for p in rows(lock.get("packages")):
        name = text(p.get("name"))
        answer["pinned"].append(normal(name))
        files = rows(p.get("wheels")) + rows([p.get("sdist")])
        if "vcs" in p or "directory" in p or "archive" in p or p.get("index") and not PYPI.match(text(p["index"])) \
                or any("path" in f or not PYPI.match(text(f.get("url")) or text(p.get("index"))) for f in files):
            outside(name)
    end()

lock, project = toml("uv.lock"), toml("pyproject.toml")
answer["requires"] = text(lock.get("requires-python"))
options = choose(table(table(project.get("project")).get("optional-dependencies")), table(project.get("dependency-groups")))
run = subprocess.run([uv, "export", "--frozen", "--no-dev", "--no-emit-project", "--format", "requirements.txt", "--quiet", "--no-header", "--no-annotate", *options],
                     stdin=subprocess.DEVNULL, capture_output=True, text=True, errors="replace")
if run.returncode:
    sys.stderr.write(run.stderr)
    sys.exit(run.returncode)
answer["list"] = run.stdout
sources = {}
for p in rows(lock.get("package")):
    sources.setdefault((normal(text(p.get("name"))), text(p.get("version"))), []).append(table(p.get("source")))
for line in re.sub(r"\\\r?\n", " ", run.stdout).splitlines():
    if not line.strip() or line.startswith("#"):
        continue
    m = NAME.match(line)
    if m is None or not line[m.end():].startswith("=="):
        outside(m[1] if m else line.split()[-1])
        continue
    name, version = normal(m[1]), re.match(r"==\s*([^\s;]+)", line[m.end():])[1]
    answer["pinned"].append(name)
    found = sources.get((name, version), [])
    if not found or any(not PYPI.match(text(s.get("registry"))) for s in found):
        outside(m[1])
end()
