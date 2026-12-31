// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"errors"
	"path"
	"regexp"
	"slices"
	"strings"
)

// PackagesFolder is where Keelstead puts the packages of a Python version. Our
// images look there, and the site can only read it.
const PackagesFolder = "python_packages"

var (
	pythonName = regexp.MustCompile(`^python(3(\.[0-9]+)?)?$`)
	// moduleName is shop.wsgi, and appName the same with the object after it.
	moduleName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*$`)
	appName    = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_][A-Za-z0-9_]*)*):[A-Za-z_][^/]*$`)

	// pythonServers are the usual programs that load the module of an
	// application by its name.
	pythonServers = strings.Fields("gunicorn uvicorn hypercorn daphne granian waitress-serve celery flask fastapi django-admin")
	// serverFiles take a file that decides about code, and serverFolders a
	// folder with modules.
	serverFiles   = strings.Fields("-c --config --env-file --log-config --log-config-json")
	serverFolders = strings.Fields("--chdir --app-dir --working-dir --workdir --pythonpath")
	// serverFlags take no value. The word after any other option is its value.
	serverFlags = strings.Fields(`-D -R -h -v --access-log --capture-output --check-config --daemon --debug --do-handshake-on-connect
	--enable-stdio-inheritance --factory --help --initgroups --log-syslog --no-access-log --no-date-header --no-proxy-headers
	--no-sendfile --no-server-header --no-use-colors --preload --preload-app --print-config --proxy-headers --proxy-protocol
	--quiet --reload --reuse-port --spew --strip-header-spaces --suppress-ragged-eofs --use-colors --version`)
)

func isPython(program string) bool { return pythonName.MatchString(path.Base(program)) }

func isPythonServer(program string) bool { return slices.Contains(pythonServers, path.Base(program)) }

// pythonFiles lists what a command of Python loads by name. It knows Python
// itself and the usual servers.
func pythonFiles(words []string, dir string) (list []Loaded, err error) {
	program, rest := words[0], words[1:]
	if !isPython(program) {
		return serverLoads(path.Base(program), rest, dir), nil
	}
	for i := 0; i < len(rest); i++ {
		word := rest[i]
		if !strings.HasPrefix(word, "-") || word == "-" {
			if word == "-" {
				return list, FoldersUnclear
			}
			file := loadedFile(word, dir)
			if at := path.Join(ProjectFolder, file.Path); !path.IsAbs(file.Path) && (at == ProjectFolder || at == path.Clean(dir)) {
				return append(list, file), FoldersUnclear // Its __main__.py decides.
			}
			return append(list, file), nil
		}
		if strings.HasPrefix(word, "--") {
			if word == "--check-hash-based-pycs" {
				i++
			}
			continue
		}
		// Short options can be written together, and the last one takes a value.
		at := strings.IndexAny(word, "cmWX")
		if at < 0 {
			continue
		}
		option, value := word[at], word[at+1:]
		if value == "" {
			if i++; i == len(rest) {
				return list, FoldersUnclear
			}
			value = rest[i]
		}
		switch option {
		case 'c':
			return list, FoldersUnclear
		case 'm':
			if isPythonServer(value) {
				return append(list, serverLoads(value, rest[i+1:], dir)...), nil
			}
			if !moduleName.MatchString(value) {
				return list, FoldersUnclear
			}
			module := loadedModule(value, dir)
			module.Optional = true // It can be a part of Python itself.
			return append(list, module), nil
		}
	}
	return list, FoldersUnclear
}

func loadedFile(name, dir string) Loaded {
	at := name
	if !path.IsAbs(at) {
		at = path.Join(dir, at)
	}
	l := Loaded{Name: name, Path: strings.TrimPrefix(path.Clean(at), ProjectFolder+"/")}
	if l.Path == ProjectFolder {
		l.Path = "."
	}
	return l
}

func loadedModule(name, dir string) Loaded {
	l := loadedFile(strings.ReplaceAll(name, ".", "/"), dir)
	l.Name, l.Dotted = name, true
	return l
}

// serverLoads finds the application and the files in the words of a server.
func serverLoads(program string, words []string, dir string) (list []Loaded) {
	type option struct{ name, value string }
	var options []option
	var plain []string
	for i := 0; i < len(words); i++ {
		word := words[i]
		if !strings.HasPrefix(word, "-") {
			plain = append(plain, word)
			continue
		}
		if word == "-" {
			continue
		}
		name, value, joined := strings.Cut(word, "=")
		if strings.HasPrefix(word, "--") {
			name = wholeOption(name)
		} else {
			// Short options can be written together, and the last one can have its
			// value right behind it: -Rcconf.py.
			for len(word) > 2 && strings.Contains("DRhv", word[1:2]) {
				word = "-" + word[2:]
			}
			name, value, joined = word[:2], strings.TrimPrefix(word[2:], "="), len(word) > 2
		}
		if !joined && !slices.Contains(serverFlags, name) && i+1 < len(words) && (words[i+1] == "-" || !strings.HasPrefix(words[i+1], "-")) {
			i++
			value = words[i]
		}
		options = append(options, option{name, value})
	}
	for _, o := range options {
		if slices.Contains(serverFolders, o.name) {
			for _, folder := range strings.Split(o.value, ",") {
				l := loadedFile(folder, dir)
				l.Folder = true
				list = append(list, l)
			}
			if o.name != "--pythonpath" {
				dir = path.Join(ProjectFolder, list[len(list)-1].Path)
				if path.IsAbs(list[len(list)-1].Path) {
					dir = list[len(list)-1].Path
				}
			}
		}
	}
	module := func(name string) {
		if program == "flask" || program == "fastapi" {
			// They also take the path of a file, and Flask one without its ending.
			if at, _, _ := strings.Cut(name, ":"); strings.HasSuffix(at, ".py") {
				list = append(list, loadedFile(at, dir))
				return
			} else if strings.Contains(at, "/") {
				l := loadedFile(at, dir)
				l.Dotted = true
				list = append(list, l)
				return
			}
		}
		if m := appName.FindStringSubmatch(name); m != nil {
			name = m[1]
		}
		if moduleName.MatchString(name) {
			list = append(list, loadedModule(name, dir))
		} else if name, _, _ = strings.Cut(name, ":"); strings.HasSuffix(name, ".py") {
			list = append(list, loadedFile(name, dir))
		}
	}
	for _, o := range options {
		switch {
		case o.name == "-A" || o.name == "--app":
			module(o.value)
		case o.name == "-c" && program == "celery": // How many tasks run at once.
		case o.name == "--config" && program == "celery":
			module(o.value)
		case !slices.Contains(serverFiles, o.name) || o.value == "":
		case program == "gunicorn" && strings.HasPrefix(o.value, "python:"):
			module(strings.TrimPrefix(o.value, "python:"))
		default:
			list = append(list, loadedFile(strings.TrimPrefix(o.value, "file:"), dir))
		}
	}
	for _, name := range plain {
		switch program {
		case "celery", "flask", "django-admin":
			// Their other words are commands, such as worker or run.
		case "fastapi":
			if strings.HasSuffix(name, ".py") {
				module(name)
			}
		default:
			module(name)
		}
	}
	return list
}

// wholeOption completes the beginning of an option that names code or takes no
// value, as argparse does.
func wholeOption(name string) string {
	if len(name) < 4 || !strings.HasPrefix(name, "--") || slices.Contains([]string{"--app", "--env", "--log"}, name) {
		return name // Or an option of its own.
	}
	for _, list := range [][]string{serverFiles, serverFolders, serverFlags} {
		if slices.Contains(list, name) {
			return name
		}
	}
	for _, list := range [][]string{serverFiles, serverFolders, serverFlags} {
		for _, whole := range list {
			if strings.HasPrefix(whole, name) {
				return whole
			}
		}
	}
	return name
}

// pythonLoads lists what these variables make Python and the usual servers load
// by name.
func pythonLoads(name, value, dir string) (list []Loaded) {
	switch name {
	case "PYTHONPATH":
		for _, at := range strings.Split(value, ":") {
			if at != "" {
				list = append(list, loadedFile(at, dir))
			}
		}
	case "PYTHONNOUSERSITE":
		if value == "" {
			// Then Python also looks in the home folder, which the site can write.
			list = append(list, loadedFile("/tmp/.local", dir))
		}
	case "GUNICORN_CMD_ARGS":
		words, err := CommandWords(value)
		if err != nil && strings.TrimSpace(value) != "" {
			return []Loaded{loadedFile("/", dir)} // Nobody knows what it loads.
		}
		return serverLoads("gunicorn", words, dir)
	case "DJANGO_SETTINGS_MODULE", "CELERY_CONFIG_MODULE":
		if moduleName.MatchString(value) {
			list = append(list, loadedModule(value, dir))
		}
	case "FLASK_APP":
		return serverLoads("flask", []string{"--app", value}, dir)
	case "PYTHONHOME", "PYTHONSTARTUP", "PYTHONUSERBASE", "PYTHONPYCACHEPREFIX", "UVICORN_APP_DIR", "UVICORN_ENV_FILE", "UVICORN_LOG_CONFIG", "FLASK_ENV_FILE":
		if value != "" {
			list = append(list, loadedFile(value, dir))
		}
	}
	return list
}

// maxGroups is far more than a project has.
const maxGroups = 20

var groupName = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._-]{0,62}[A-Za-z0-9])?$`)

// ValidGroups checks the names of extras and groups of a Python project.
func ValidGroups(names []string) error {
	seen := map[string]bool{}
	for _, name := range names {
		if !groupName.MatchString(name) || seen[name] || len(names) > maxGroups {
			return errors.New("expected up to 20 names of extras or groups, such as production")
		}
		seen[name] = true
	}
	return nil
}
