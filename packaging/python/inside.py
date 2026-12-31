# SPDX-License-Identifier: AGPL-3.0-only
# Runs inside the image, started by test.sh.
import ctypes
import datetime
import hashlib
import http.server
import importlib.util
import os
import shutil
import sqlite3
import ssl
import sys
import sysconfig
import threading
import urllib.request
import zoneinfo

failed = []


def same(what, got, want):
    if got != want:
        failed.append(f"{what}: got {got}, expected {want}")


same("version", "%d.%d" % sys.version_info[:2], sys.argv[1])
same("PYTHON_VERSION", os.environ.get("PYTHON_VERSION"), "%d.%d.%d" % sys.version_info[:3])
same("user", (os.getuid(), os.getgid()), (65532, 65532))
same("folder", os.getcwd(), "/app")
same("PYTHONUNBUFFERED", os.environ.get("PYTHONUNBUFFERED"), "1")
same("PYTHONDONTWRITEBYTECODE", sys.dont_write_bytecode, True)
same("ABI", sysconfig.get_config_var("SOABI").split("-")[1], sys.argv[1].replace(".", ""))
same("free-threaded", bool(sysconfig.get_config_var("Py_GIL_DISABLED")), False)

# No package manager, under no name.
for name in ("pip", "pip3", "uv", "poetry", "pipenv", "conda", "easy_install"):
    if shutil.which(name):
        failed.append(f"{name} is there")
for name in ("pip", "ensurepip", "setuptools"):
    if importlib.util.find_spec(name):
        failed.append(f"the module {name} is there")

# The packages of the site: their folder, a .pth file in it and a program.
import keelstead_sample  # noqa: E402

same("module", keelstead_sample.__file__, "/app/python_packages/keelstead_sample.py")
same(".pth", "/app/python_packages/from_pth" in sys.path, True)
same("program", shutil.which("sample"), "/app/python_packages/bin/sample")
same("the own folder comes first", sys.path[0], "/app")

# What packages from CI look for.
for name in ("libpq.so.5", "libmariadb.so.3"):
    try:
        ctypes.CDLL(name)
    except OSError as e:
        failed.append(str(e))
if not ssl.create_default_context().get_ca_certs():
    failed.append("no certificates")

# Only /tmp can be written.
open("/tmp/a", "w").close()
for folder in ("/app", "/", "/usr/local/bin", "/usr/local/lib", "/home"):
    if os.access(folder, os.W_OK):
        failed.append(f"{folder} can be written")

# It answers, and time zones, SQLite and checksums are complete.
server = http.server.HTTPServer(("0.0.0.0", 3000), http.server.SimpleHTTPRequestHandler)
threading.Thread(target=server.serve_forever, daemon=True).start()
same("answer", urllib.request.urlopen("http://127.0.0.1:3000/inside.py").status, 200)
same("time zone", datetime.datetime(2026, 7, 1, tzinfo=zoneinfo.ZoneInfo("Europe/Berlin")).utcoffset(), datetime.timedelta(hours=2))
same("SQLite", sqlite3.connect(":memory:").execute("select 1").fetchone(), (1,))
same("sum", hashlib.sha256(b"").hexdigest()[:8], "e3b0c442")

for text in failed:
    print("FAILED:", text, file=sys.stderr)
print(f"Python {sys.version.split()[0]}, {sysconfig.get_config_var('SOABI')}, {ssl.OPENSSL_VERSION}")
sys.exit(bool(failed))
