// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"encoding/json"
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
	StartMissing StartError = "start_missing"
)

func (e StartError) Error() string {
	switch e {
	case StartShell:
		return "write the program itself, for example node dist/main.js; Keelstead starts it without a shell"
	case StartPackage:
		return "npm, npx, yarn and pnpm are not on the server; write the command behind the script, for example node dist/main.js"
	case StartMissing:
		return "a Node.js site from files needs a start command, for example node server.js"
	}
	return "write the start command in one line, for example node server.js"
}

func startCode(code string) bool {
	return slices.Contains([]StartError{StartInvalid, StartShell, StartPackage, StartMissing}, StartError(code))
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
	"--use-env-proxy", "--use-openssl-ca", "--use-system-ca", "--experimental-strip-types", "--experimental-transform-types", "--experimental-vm-modules"}

// startFiles lists the files inside the project that a start command loads. It
// refuses a command that leaves open which ones, because only sites with
// writable folders need the answer and guessing would be worse than asking.
func startFiles(words []string, dir string) (list []string, err error) {
	add := func(name string) error {
		if !path.IsAbs(name) {
			name = path.Join(dir, name)
		}
		if name = path.Clean(name); name == ProjectFolder || name == dir {
			return FoldersUnclear // package.json decides.
		}
		if rel, ok := strings.CutPrefix(name, ProjectFolder+"/"); ok {
			list = append(list, rel)
		}
		return nil
	}
	if strings.Contains(words[0], "/") {
		if err = add(words[0]); err != nil || !isNode(words[0]) && len(list) > 0 {
			return list, err
		}
	}
	if !isNode(words[0]) {
		return nil, FoldersUnclear
	}
	for i := 1; i < len(words); i++ {
		option, value, joined := strings.Cut(words[i], "=")
		if name, long := strings.CutPrefix(option, "--"); long {
			option = "--" + strings.ReplaceAll(name, "_", "-") // Node.js reads both.
		}
		switch {
		case !strings.HasPrefix(words[i], "-"):
			return list, add(words[i])
		case slices.Contains(nodeFiles, option):
			if !joined {
				if i++; i == len(words) {
					return nil, FoldersUnclear
				}
				value = words[i]
			}
			if strings.Contains(value, ":") {
				return nil, FoldersUnclear // An address such as file: or data:
			}
			if err = add(value); err != nil {
				return nil, err
			}
		case option == "--eval" || option == "--print" || option == "--build-snapshot-config":
			return nil, FoldersUnclear
		case !(joined && strings.HasPrefix(option, "--")) && !strings.HasPrefix(option, "--no-") && !slices.Contains(nodeFlags, option):
			return nil, FoldersUnclear
		}
	}
	return nil, FoldersUnclear
}

// ValidStartFolders refuses a writable folder with code that this command
// starts. Otherwise the site could change what its next start runs. It knows
// only the names: links, and what the start file loads, need the files.
func ValidStartFolders(list []Folder, words []string, dir string) error {
	if len(list) == 0 {
		return nil
	}
	files, err := startFiles(words, dir)
	if err != nil {
		return err
	}
	for _, f := range list {
		name := strings.ToLower(f.Path)
		if slices.Contains(strings.Split(name, "/"), "node_modules") {
			return FoldersModules
		}
		for _, file := range files {
			if inside(strings.ToLower(file), name) {
				return FoldersStart
			}
		}
	}
	return nil
}
