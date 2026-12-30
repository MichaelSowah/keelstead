// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"
)

// FileRules says what a version from files needs on one type of site. This is
// the only list of the types that can have one.
type FileRules struct {
	// Served is a folder with the public files, which the version must name.
	Served bool
	// Start is a command of its own. Otherwise the image knows what to run.
	Start bool
	// Origins are the places its files can come from.
	Origins []string
}

// From reports whether files can come from this place.
func (r FileRules) From(origin string) bool { return slices.Contains(r.Origins, origin) }

func (s Spec) FileRules() (FileRules, bool) {
	switch s.Type {
	case "php":
		return FileRules{Served: true, Origins: []string{"zip", "github", "ci"}}, true
	case "node":
		// A repository has the source and not the finished build.
		return FileRules{Start: true, Origins: []string{"zip", "ci"}}, true
	}
	return FileRules{}, false
}

// Reserves reports a variable that this site cannot set beside a version. A
// finished image decides about all of them, except the PHP server's own once
// the version has a root folder.
func (s Spec) Reserves(c Candidate, name string) bool {
	if s.Type == "php" && c.Folder == "" || s.Type != "php" && !c.FromFiles() {
		return false
	}
	return c.Reserves(name)
}

// StartError is a refusal code for a start command.
type StartError string

const (
	StartInvalid StartError = "start_invalid"
	StartShell   StartError = "start_shell"
	StartPackage StartError = "start_package"
	// StartRequired says that there is no command, StartMissing that its file is
	// not in the build.
	StartRequired StartError = "start_required"
	StartMissing  StartError = "start_missing"
	StartAddress  StartError = "start_address"
)

func (e StartError) Error() string {
	switch e {
	case StartShell:
		return "write the program itself, for example node dist/main.js; Keelstead starts it without a shell"
	case StartPackage:
		return "npm, npx, yarn and pnpm are not on the server; write the command behind the script, for example node dist/main.js"
	case StartAddress:
		return "write a file that Node.js loads first as a plain path, for example --import=./instrument.mjs; addresses such as file: or data: are not possible"
	case StartMissing:
		return "the start command names a file that is not in the build"
	case StartRequired:
		return "a Node.js site from files needs a start command, for example node server.js"
	}
	return "write the start command in one line, for example node server.js"
}

func startCode(code string) bool {
	return slices.Contains([]StartError{StartInvalid, StartShell, StartPackage, StartRequired, StartMissing, StartAddress}, StartError(code))
}

// ParseStart reads a start command: one program with its arguments.
func ParseStart(line string) ([]string, error) {
	words, err := CommandWords(line)
	if err != nil {
		return nil, StartInvalid
	}
	return words, validStart(words)
}

// validStart refuses the usual ways to start a script in place of the program.
// The names are there to help. They guard nothing: the image has no package
// manager, and the program can do in its container what it likes anyway.
func validStart(words []string) error {
	if len(words) == 0 || len(words) > maxWords || strings.TrimSpace(words[0]) == "" {
		return StartInvalid
	}
	// The saved command has to read the same when somebody opens it again.
	line := CommandLine(words)
	if again, err := CommandWords(line); err != nil || len(line) > MaxCommand || !slices.Equal(again, words) {
		return StartInvalid
	}
	switch path.Base(words[0]) {
	case "sh", "bash", "rbash", "dash", "ash", "zsh", "ksh", "busybox", "env":
		return StartShell
	case "npm", "npx", "yarn", "yarnpkg", "pnpm", "pnpx", "corepack":
		return StartPackage
	}
	if isNode(words[0]) {
		// It runs a script of package.json, in a shell. The word after an option
		// can be its value, so only another one is surely the file.
		value := false
		for _, w := range words[1:] {
			if w == "--run" || strings.HasPrefix(w, "--run=") {
				return StartPackage
			}
			option := strings.HasPrefix(w, "-")
			if !option && !value {
				break
			}
			value = option && !strings.Contains(w, "=")
		}
		if hasAddress(words) {
			return StartAddress
		}
	}
	return nil
}

func isNode(program string) bool {
	name := path.Base(program)
	return name == "node" || name == "nodejs"
}

// EncodeStart returns the one text for a start command.
func EncodeStart(words []string) string {
	b, _ := json.Marshal(words)
	return string(b)
}

// StartWords reads the saved start command and checks it again.
func (t Tree) StartWords() ([]string, error) {
	var words []string
	if err := json.Unmarshal([]byte(t.Start), &words); err != nil || EncodeStart(words) != t.Start {
		return nil, StartInvalid
	}
	return words, validStart(words)
}

// StartLine is the start command as somebody writes it, or empty.
func (t Tree) StartLine() string {
	words, err := t.StartWords()
	if err != nil {
		return ""
	}
	return CommandLine(words)
}

// WorkDir is the folder that the containers of a version from files start in.
// PHP finds its files by the root folder and always starts in the project.
func (c Candidate) WorkDir() string {
	if c.Tree.Start == "" {
		return ProjectFolder
	}
	return path.Join(ProjectFolder, c.Folder)
}

// nodeFiles are the options of Node.js that read a file which decides about
// code. An env file, for one, can set NODE_OPTIONS.
var nodeFiles = []string{"-r", "--require", "--import", "--loader", "--experimental-loader", "--env-file", "--env-file-if-exists",
	"--config-file", "--experimental-config-file", "--openssl-config", "--snapshot-blob"}

// nodeFlags are the usual ones without a value, beside all that begin with --no-.
var nodeFlags = []string{"--enable-source-maps", "--expose-gc", "--insecure-http-parser", "--pending-deprecation", "--preserve-symlinks",
	"--preserve-symlinks-main", "--throw-deprecation", "--trace-deprecation", "--trace-uncaught", "--trace-warnings", "--use-bundled-ca",
	"--use-env-proxy", "--use-openssl-ca", "--use-system-ca", "--inspect", "--inspect-brk", "--inspect-wait", "--watch", "--experimental-strip-types", "--experimental-transform-types", "--experimental-vm-modules"}

// nodeValues are the usual ones that read no code and take the next word.
var nodeValues = []string{"--diagnostic-dir", "--report-dir", "--report-directory", "--redirect-warnings", "--title", "--dns-result-order",
	"--conditions", "-C", "--localstorage-file", "--disable-warning", "--unhandled-rejections"}

// nodeModules are the options of nodeFiles that take a module. A name without
// ./ in front is a package there and no file of the project.
var nodeModules = []string{"-r", "--require", "--import", "--loader", "--experimental-loader"}

// Loaded is something that a start command loads by its name.
type Loaded struct {
	Name string // As in the command.
	// Path is inside the project, or absolute if it is anywhere else.
	Path string
	// Package is the name of a package, if Node.js looks for one.
	Package string
	// Module says that Node.js also finds it without its ending, and a folder by
	// its package.json.
	Module   bool
	Optional bool
}

// StartFiles lists what a start command loads by name, the program itself last.
// The error says that the command leaves open which other files there are.
func StartFiles(words []string, dir string) (list []Loaded, err error) {
	add := func(l Loaded) error {
		at := l.Name
		if !path.IsAbs(at) {
			at = path.Join(dir, at)
		}
		at = path.Clean(at)
		if l.Path = strings.TrimPrefix(at, ProjectFolder+"/"); at == ProjectFolder {
			l.Path = "."
		}
		list = append(list, l)
		if at == ProjectFolder || at == dir {
			return FoldersUnclear // package.json decides.
		}
		return nil
	}
	if len(words) == 0 {
		return nil, FoldersUnclear
	}
	if at := words[0]; strings.Contains(at, "/") && (!path.IsAbs(at) || strings.HasPrefix(path.Clean(at), ProjectFolder+"/")) {
		if err = add(Loaded{Name: at}); err != nil || !isNode(at) {
			return list, err
		}
	}
	if !isNode(words[0]) {
		return nil, FoldersUnclear
	}
	for i := 1; i < len(words); i++ {
		option, value, joined := nodeOption(words[i])
		switch {
		case !strings.HasPrefix(words[i], "-"):
			return list, add(Loaded{Name: words[i], Module: true})
		case slices.Contains(nodeFiles, option):
			if !joined {
				if i++; i == len(words) {
					return list, FoldersUnclear
				}
				value = words[i]
			}
			if value == "" || strings.HasPrefix(value, "node:") {
				return list, FoldersUnclear
			}
			l := Loaded{Name: value, Module: slices.Contains(nodeModules, option), Optional: option == "--env-file-if-exists"}
			if l.Module && !path.IsAbs(value) && !strings.HasPrefix(value, "./") && !strings.HasPrefix(value, "../") {
				l.Package = PackageName(value)
			}
			if err = add(l); err != nil {
				return list, err
			}
		case !joined && slices.Contains(nodeValues, option):
			i++
		case option == "--eval" || option == "--print" || option == "--build-snapshot-config":
			return list, FoldersUnclear
		case !(joined && strings.HasPrefix(option, "--")) && !strings.HasPrefix(option, "--no-") && !slices.Contains(nodeFlags, option):
			return list, FoldersUnclear
		}
	}
	return list, FoldersUnclear
}

// PackageName is the package of a module, such as @scope/a for @scope/a/b.
func PackageName(module string) string {
	parts := strings.SplitN(module, "/", 3)
	if strings.HasPrefix(module, "@") && len(parts) > 1 {
		return parts[0] + "/" + parts[1]
	}
	return parts[0]
}

// ValidStartFolders refuses a writable folder with code that this command
// starts. Otherwise the site could change what its next start runs. It knows
// only the names: links, and what the start file loads, need the files.
func ValidStartFolders(list []Folder, words []string, dir string) error {
	files, err := StartFiles(words, dir)
	places := files
	if len(words) > 0 && strings.Contains(words[0], "/") {
		at := words[0]
		if !path.IsAbs(at) {
			at = path.Join(dir, at)
		}
		places = append(slices.Clone(files), Loaded{Path: path.Clean(at)})
	}
	for _, file := range places {
		if elsewhere(file.Path) {
			return FoldersStart
		}
	}
	if err != nil && slices.ContainsFunc(unclearPlaces(words, dir), elsewhere) {
		return FoldersStart
	}
	if len(list) == 0 {
		return nil
	}
	if err != nil {
		return err
	}
	for _, f := range list {
		name := strings.ToLower(f.Path)
		if slices.Contains(strings.Split(name, "/"), "node_modules") {
			return FoldersModules
		}
		for _, file := range files {
			if inside(strings.ToLower(file.Path), name) {
				return FoldersStart
			}
		}
	}
	return nil
}

// elsewhere reports a path outside the project and the programs of the image.
// Every site can write in /uploads and /tmp, also without a folder of its own,
// and /proc has other names for all of them.
func elsewhere(at string) bool {
	return path.IsAbs(at) && at != ProjectFolder && !slices.ContainsFunc([]string{ProjectFolder, "/usr", "/bin", "/lib", "/etc"}, func(top string) bool { return inside(at, top) })
}

// isCode reports a word that is surely the file and no value of an option. What
// follows is for the program.
func isCode(word string) bool {
	return slices.Contains([]string{".js", ".mjs", ".cjs", ".ts", ".mts", ".cts"}, path.Ext(word))
}

// hasAddress reports an option of Node.js whose module is no plain path or
// package. Node.js reads it as an address, where %61 is an a and a tab nothing.
func hasAddress(words []string) bool {
	value := false
	for i := 1; i < len(words); i++ {
		option, module, joined := nodeOption(words[i])
		switch {
		case !strings.HasPrefix(words[i], "-"):
			if !value || isCode(words[i]) {
				return false
			}
			value = false
		case option == "--entry-url":
			return true
		case slices.Contains(nodeModules, option):
			if value = false; !joined {
				if i++; i == len(words) {
					return false
				}
				module = words[i]
			}
			if strings.ContainsFunc(strings.TrimPrefix(module, "node:"), func(r rune) bool { return r < ' ' || strings.ContainsRune(`:%?#\`, r) }) {
				return true
			}
		default:
			value = !joined && option != "--" && !strings.HasPrefix(option, "--no-") && !slices.Contains(nodeFlags, option)
		}
	}
	return false
}

// unclearPlaces are the files that a command of Node.js can load, although
// StartFiles does not know all its options. The word after an unknown option
// is its value or the file, so it counts, and so does one after that.
func unclearPlaces(words []string, dir string) (places []string) {
	if len(words) == 0 || !isNode(words[0]) {
		return nil
	}
	add := func(at string) {
		if !path.IsAbs(at) {
			at = path.Join(dir, at)
		}
		places = append(places, path.Clean(at))
	}
	value := false
	for i := 1; i < len(words); i++ {
		option, file, joined := nodeOption(words[i])
		switch {
		case !strings.HasPrefix(words[i], "-"):
			if add(words[i]); !value || isCode(words[i]) {
				return places
			}
			value = false
		case slices.Contains(nodeFiles, option):
			if value = false; !joined {
				if i++; i == len(words) {
					return places
				}
				file = words[i]
			}
			add(file)
		case !joined && slices.Contains(nodeValues, option):
			i++
		default:
			value = !joined && option != "--" && !strings.HasPrefix(option, "--no-") && !slices.Contains(nodeFlags, option)
		}
	}
	return places
}

// nodeOption cuts the value off. Node.js reads both kinds of dashes.
func nodeOption(word string) (option, value string, joined bool) {
	option, value, joined = strings.Cut(word, "=")
	if name, long := strings.CutPrefix(option, "--"); long {
		option = "--" + strings.ReplaceAll(name, "_", "-")
	}
	return
}

// NodeMemory is the option for the data space of Node.js, for a container with
// this much memory in MiB. Node.js alone takes nearly the same in every one.
// The rest is for buffers, compiled code and compression. Both shares were
// measured with a program that fills its space.
func NodeMemory(limit int64) string {
	share := limit * 60 / 100
	if limit < 512 {
		share = limit / 2
	}
	return fmt.Sprintf("--max-old-space-size=%d", share)
}

// NodeAddition is what Keelstead tells a program about its address. Next.js
// answers only inside its own container without the last one.
func NodeAddition(port int) Addition {
	return Addition{Values: []string{fmt.Sprintf("PORT=%d", port), "HOST=0.0.0.0", "HOSTNAME=0.0.0.0"}}
}

// optionWords splits NODE_OPTIONS as Node.js does: at spaces, with double quotes
// only, and with a backslash only between them.
func optionWords(value string) (words []string, err error) {
	quoted, fresh := false, true
	for i := 0; i < len(value); i++ {
		switch c := value[i]; {
		case c == ' ' && !quoted:
			fresh = true
			continue
		case c == '"':
			quoted = !quoted
			continue
		case c == '\\' && quoted:
			if i++; i == len(value) {
				return nil, NodeUnclear
			}
		}
		if fresh {
			words, fresh = append(words, ""), false
		}
		words[len(words)-1] += value[i : i+1]
	}
	if quoted {
		return nil, NodeUnclear
	}
	return words, nil
}

// LoadedByVariables lists what these variables make Node.js load by name.
func (c Candidate) LoadedByVariables(name, value string) (list []Loaded) {
	add := func(places ...string) {
		for _, at := range places {
			if at == "" {
				continue
			}
			if !path.IsAbs(at) {
				at = path.Join(c.WorkDir(), at)
			}
			list = append(list, Loaded{Name: at, Path: strings.TrimPrefix(path.Clean(at), ProjectFolder+"/")})
		}
	}
	switch name {
	case "NODE_OPTIONS":
		// Any program that no folder has.
		if words, err := optionWords(value); err == nil {
			list, _ = StartFiles(append(append([]string{"node"}, words...), "/usr/local/bin/node"), c.WorkDir())
		}
	case "PATH", "NODE_PATH", "GCONV_PATH", "LD_LIBRARY_PATH", "LD_PRELOAD", "LD_AUDIT":
		add(strings.FieldsFunc(value, func(r rune) bool { return r == ':' || r == ' ' && strings.HasPrefix(name, "LD_") })...)
	case "NODE_COMPILE_CACHE", "OPENSSL_CONF", "OPENSSL_MODULES", "OPENSSL_ENGINES":
		add(value)
	}
	return list
}

// TakesVariables refuses a variable that makes the next start load code from a
// place that the site can write. The start command has the same rule.
func (c Candidate) TakesVariables(values []string) error {
	if c.Tree.Start == "" {
		return nil
	}
	folders, err := c.WritableFolders()
	if err != nil {
		return err
	}
	for _, v := range values {
		name, value, _ := strings.Cut(v, "=")
		if name == "NODE_OPTIONS" {
			words, err := optionWords(value)
			if err != nil {
				return fmt.Errorf("%w: %s", NodeUnclear, name)
			}
			words = append(append([]string{"node"}, words...), "/usr/local/bin/node")
			if hasAddress(words) {
				return fmt.Errorf("%w: %s", NodeUnclear, name)
			}
			switch err = ValidStartFolders(folders, words, c.WorkDir()); err {
			case nil:
			case FoldersUnclear:
				return fmt.Errorf("%w: %s", NodeUnclear, name)
			default:
				return fmt.Errorf("%w: %s", NodeSetting, name)
			}
			continue
		}
		for _, l := range c.LoadedByVariables(name, value) {
			// What Node.js compiled in /tmp is gone with the container.
			if elsewhere(l.Path) && !(name == "NODE_COMPILE_CACHE" && inside(l.Path, "/tmp")) ||
				slices.ContainsFunc(folders, func(f Folder) bool { return inside(strings.ToLower(l.Path), strings.ToLower(f.Path)) }) {
				return fmt.Errorf("%w: %s", NodeSetting, name)
			}
		}
	}
	return nil
}
