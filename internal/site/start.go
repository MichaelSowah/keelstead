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
	// Public is a site that nothing runs for. Its version keeps only the public
	// folder, in the store of package static, so it is never a Tree.
	Public bool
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
	case "go":
		// Nor is Go built on the server.
		return FileRules{Start: true, Origins: []string{"zip", "ci"}}, true
	case "python":
		// What somebody writes is what runs. Only its packages are missing.
		return FileRules{Start: true, Origins: []string{"zip", "github", "ci"}}, true
	case "static":
		return FileRules{Public: true, Origins: []string{"zip", "github", "ci"}}, true
	}
	return FileRules{}, false
}

// OwnStart reports a type whose versions from files have a start command of their
// own. Their program answers visitors itself, so no folder of them is served.
func (s Spec) OwnStart() bool {
	rules, _ := s.FileRules()
	return rules.Start
}

// TakesCI reports a site with versions that CI can send. A proxy has none.
func (s Spec) TakesCI() bool { return s.Type != "proxy" }

// Reserves reports a variable that this site cannot set beside a version. A
// finished image decides about all of them, except the PHP server's own once
// the version has a root folder.
func (s Spec) Reserves(c Candidate, name string) bool {
	if s.Type == "php" && c.Folder == "" || s.Type != "php" && !c.FromFiles() {
		return false
	}
	if s.Type == "go" || s.Type == "python" {
		return slices.Contains(ownAddress(s.Type), name) || c.sets(name)
	}
	return c.Reserves(name)
}

// ownAddress are the variables that tell a program of Go or Python where it has
// to answer. The usual server uvicorn has names of its own.
func ownAddress(kind string) []string {
	if kind == "python" {
		return []string{"PORT", "HOST", "UVICORN_HOST", "UVICORN_PORT"}
	}
	return []string{"PORT", "HOST"}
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
		return "write the program itself, for example node dist/main.js, gunicorn shop.wsgi or ./api; Keelstead starts it without a shell"
	case StartPackage:
		return "npm, npx, yarn, pnpm, uv, poetry and pip are not on the server; write the command behind them, for example node dist/main.js or uvicorn main:app"
	case StartAddress:
		return "write a file that Node.js loads first as a plain path, for example --import=./instrument.mjs; addresses such as file: or data: are not possible"
	case StartMissing:
		return "the start command names a file that is not in the build"
	case StartRequired:
		return "a site from files of this type needs a start command, for example node server.js, gunicorn shop.wsgi or ./api"
	}
	return "write the start command in one line, for example node server.js, gunicorn shop.wsgi or ./api"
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
	case "npm", "npx", "yarn", "yarnpkg", "pnpm", "pnpx", "corepack", "uv", "uvx", "poetry", "pipenv", "pdm", "hatch", "pip", "pip3":
		return StartPackage
	}
	if isPython(words[0]) && len(words) > 2 && words[1] == "-m" && slices.Contains([]string{"uv", "poetry", "pipenv", "pdm", "hatch", "pip"}, words[2]) {
		return StartPackage
	}
	if isNode(words[0]) {
		// It runs a script of package.json, in a shell.
		if slices.ContainsFunc(readNode(words[1:]), func(w nodeWord) bool { return w.option == "--run" }) {
			return StartPackage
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

// The options of Node.js in our images. testdata/node-options.txt has the lists
// that Node.js gives. What is in none of these is unclear: another option, or
// one that changes what the other words mean.
var (
	// nodeFiles read a file which decides about code. An env file, for one, can
	// set NODE_OPTIONS.
	nodeFiles = strings.Fields(`-r --require --import --loader --experimental-loader
	--env-file --env-file-if-exists --config-file --experimental-config-file --openssl-config --snapshot-blob`)
	// nodeModules are those that take a module. A name without ./ in front is a
	// package there and no file of the project.
	nodeModules = nodeFiles[:5]
	// nodeLoads read code in a way of their own.
	nodeLoads = strings.Fields(`--bench-reporter --build-sea --build-snapshot-config --experimental-package-map --experimental-sea-config --test-global-setup
	--test-reporter --vfs-load`)
	// nodeText have the program as text.
	nodeText = strings.Fields("-e --eval -p --print -pe")
	// nodeValues read no code and take the next word.
	nodeValues = strings.Fields(`--allow-fs-read --allow-fs-write --bench-isolation --bench-name-pattern --bench-reporter-destination --bench-samples
	--bench-warmup --conditions --cpu-prof-dir --cpu-prof-interval --cpu-prof-name --debug-port --diagnostic-dir --disable-proto
	--disable-warning --dns-result-order --experimental-test-isolation --experimental-test-tag-filter --heap-prof-dir
	--heap-prof-interval --heap-prof-name --heapsnapshot-near-heap-limit --heapsnapshot-signal --icu-data-dir --input-type
	--inspect-port --inspect-publish-uid --localstorage-file --max-http-header-size --max-old-space-size-percentage
	--network-family-autoselection-attempt-timeout --process-timeout --redirect-warnings --report-dir --report-directory
	--report-filename --report-signal --secure-heap --secure-heap-min --security-revert --security-reverts --stack-trace-limit
	--test-concurrency --test-coverage-branches --test-coverage-exclude --test-coverage-functions --test-coverage-include
	--test-coverage-lines --test-isolation --test-name-pattern --test-random-seed --test-reporter-destination
	--test-rerun-failures --test-shard --test-skip-pattern --test-timeout --title --tls-cipher-list --tls-keylog
	--trace-event-categories --trace-event-file-pattern --trace-require-module --unhandled-rejections --use-largepages
	--v8-pool-size --watch-kill-signal --watch-path -C`)
	// nodeFlags take nothing, like all that begin with --no-.
	nodeFlags = strings.Fields(`--abort-on-uncaught-exception --addons --allow-addons --allow-child-process --allow-ffi --allow-fs-vfs --allow-inspector
	--allow-net --allow-openssl-store --allow-wasi --allow-worker --async-context-frame --cpu-prof --debug
	--debug-arraybuffer-allocations --debug-brk --deprecation --disable-sigusr1 --disable-wasm-trap-handler
	--disallow-code-generation-from-strings --enable-etw-stack-walking --enable-fips --enable-fips-indicator-events
	--enable-network-family-autoselection --enable-source-maps --es-module-specifier-resolution --experimental-abortcontroller
	--experimental-addon-modules --experimental-bench --experimental-detect-module --experimental-dtls --experimental-eventsource
	--experimental-fetch --experimental-ffi --experimental-global-customevent --experimental-global-navigator
	--experimental-global-webcrypto --experimental-import-meta-resolve --experimental-import-text
	--experimental-inspector-network-resource --experimental-json-modules --experimental-modules --experimental-network-inspection
	--experimental-print-required-tla --experimental-quic --experimental-repl-await --experimental-report
	--experimental-require-module --experimental-shadow-realm --experimental-specifier-resolution --experimental-sqlite
	--experimental-storage-inspection --experimental-stream-iter --experimental-strip-private-modules --experimental-strip-types
	--experimental-test-coverage --experimental-test-module-mocks --experimental-test-snapshots --experimental-top-level-await
	--experimental-transform-types --experimental-vfs --experimental-vm-modules --experimental-wasi-unstable-preview1
	--experimental-wasm-modules --experimental-web-worker --experimental-websocket --experimental-webstorage --experimental-worker
	--experimental-worker-inspection --expose-gc --expose-internals --extra-info-on-fatal-exception --force-async-hooks-checks
	--force-context-aware --force-fips --force-node-api-uncaught-exceptions-policy --frozen-intrinsics --global-search-paths
	--harmony-shadow-realm --heap-prof --http-parser --insecure-http-parser --inspect --inspect-brk --inspect-brk-node
	--inspect-wait --interpreted-frames-native-stack --jitless --max-heap-size --max-old-space-size --max-semi-space-size
	--napi-modules --network-family-autoselection --node-memory-debug --node-snapshot --openssl-legacy-provider
	--openssl-shared-config --pending-deprecation --perf-basic-prof --perf-basic-prof-only-functions --perf-prof
	--perf-prof-unwinding-info --permission --permission-audit --preserve-symlinks --preserve-symlinks-main --prof
	--report-compact --report-exclude-env --report-exclude-network --report-on-fatalerror --report-on-process-timeout
	--report-on-signal --report-uncaught-exception --require-module --strip-types --test-coverage-include-all --test-forbid-only
	--test-force-exit --test-only --test-randomize --test-udp-no-try-send --test-update-snapshots --throw-deprecation
	--tls-max-v1.2 --tls-max-v1.3 --tls-min-v1.0 --tls-min-v1.1 --tls-min-v1.2 --tls-min-v1.3 --trace-deprecation --trace-env
	--trace-env-js-stack --trace-env-native-stack --trace-events-enabled --trace-exit --trace-promises --trace-sigint
	--trace-sync-io --trace-tls --trace-uncaught --trace-warnings --track-heap-objects --use-bundled-ca --use-env-proxy
	--use-openssl-ca --use-system-ca --verify-base-objects --warnings --watch --watch-preserve-output --webstorage
	--worker-snapshot --zero-fill-buffers`)
)

type nodeKind int

const (
	nodeUnknown nodeKind = iota
	nodeFlag
	nodeValue
	nodeFile
	nodeLoad
	nodeProgram // The value is the file, and nothing comes after it.
	nodeMaybe   // The value of an unknown option, or the file.
)

type nodeWord struct {
	kind          nodeKind
	option, value string
}

// readNode reads the words after node the way Node.js does, up to the program.
func readNode(words []string) (list []nodeWord) {
	for i := 0; i < len(words); i++ {
		if !strings.HasPrefix(words[i], "-") {
			return append(list, nodeWord{kind: nodeProgram, value: words[i]})
		}
		if words[i] == "--" {
			if i++; i < len(words) {
				list = append(list, nodeWord{kind: nodeProgram, value: words[i]})
			}
			return list
		}
		option, value, joined := nodeOption(words[i])
		w := nodeWord{option: option, value: value}
		switch {
		case slices.Contains(nodeFiles, option):
			w.kind = nodeFile
		case slices.Contains(nodeLoads, option):
			w.kind = nodeLoad
		case slices.Contains(nodeText, option):
		case slices.Contains(nodeValues, option):
			w.kind = nodeValue
		case joined && strings.HasPrefix(option, "--"), strings.HasPrefix(option, "--no-"), slices.Contains(nodeFlags, option):
			w.kind = nodeFlag
			list = append(list, w)
			continue
		default:
			list = append(list, w)
			if i+1 < len(words) && !joined && !strings.HasPrefix(words[i+1], "-") {
				i++
				list = append(list, nodeWord{kind: nodeMaybe, value: words[i]})
				if isCode(words[i]) {
					return list
				}
			}
			continue
		}
		if !joined && i+1 < len(words) {
			i++
			w.value = words[i]
		}
		list = append(list, w)
	}
	return list
}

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
	// Dotted is a module of Python, such as shop.wsgi. Its Path is shop/wsgi,
	// without an ending. Folder says that a server looks for modules in it.
	Dotted, Folder bool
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
		if err = add(Loaded{Name: at}); err != nil || !isNode(at) && !isPython(at) && !isPythonServer(at) {
			return list, err
		}
	}
	if isPython(words[0]) || isPythonServer(words[0]) {
		more, err := pythonFiles(words, dir)
		return append(list, more...), err
	}
	if !isNode(words[0]) {
		return nil, FoldersUnclear
	}
	for _, w := range readNode(words[1:]) {
		switch w.kind {
		case nodeProgram:
			return list, add(Loaded{Name: w.value, Module: true})
		case nodeFile:
			if w.value == "" || strings.HasPrefix(w.value, "node:") {
				return list, FoldersUnclear
			}
			l := Loaded{Name: w.value, Module: slices.Contains(nodeModules, w.option), Optional: w.option == "--env-file-if-exists"}
			if l.Module && !path.IsAbs(w.value) && !strings.HasPrefix(w.value, "./") && !strings.HasPrefix(w.value, "../") {
				l.Package = PackageName(w.value)
			}
			if err = add(l); err != nil {
				return list, err
			}
		case nodeUnknown, nodeLoad:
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
		if slices.ContainsFunc(strings.Split(name, "/"), func(part string) bool { return part == "node_modules" || part == PackagesFolder }) {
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
	return path.IsAbs(at) && at != ProjectFolder && at != "/dev/null" && !slices.ContainsFunc([]string{ProjectFolder, "/usr", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/etc", "/home", "/root", "/opt"}, func(top string) bool { return inside(at, top) })
}

// isCode reports a word that is surely the file and no value of an option. What
// follows is for the program.
func isCode(word string) bool {
	return slices.Contains([]string{".js", ".mjs", ".cjs", ".ts", ".mts", ".cts"}, path.Ext(word))
}

// hasAddress reports an option of Node.js whose module is no plain path or
// package. Node.js reads it as an address, where %61 is an a and a tab nothing.
func hasAddress(words []string) bool {
	return slices.ContainsFunc(readNode(words[1:]), func(w nodeWord) bool {
		return w.option == "--entry-url" || slices.Contains(nodeModules, w.option) && strings.ContainsFunc(strings.TrimPrefix(w.value, "node:"), func(r rune) bool { return r < ' ' || strings.ContainsRune(`:%?#\`, r) })
	})
}

// unclearPlaces are the files that a command of Node.js can load, although
// StartFiles does not know all its options.
func unclearPlaces(words []string, dir string) (places []string) {
	if len(words) == 0 || !isNode(words[0]) {
		return nil
	}
	for _, w := range readNode(words[1:]) {
		if !slices.Contains([]nodeKind{nodeFile, nodeLoad, nodeMaybe, nodeProgram}, w.kind) {
			continue
		}
		at := w.value
		if !path.IsAbs(at) {
			at = path.Join(dir, at)
		}
		places = append(places, path.Clean(at))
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

// StartAddition is the same for each type of site with a start command.
func (s Spec) StartAddition() Addition {
	at := fmt.Sprint(s.Port)
	switch s.Type {
	case "go":
		return Addition{Values: []string{"PORT=" + at, "HOST=0.0.0.0"}}
	case "python":
		return Addition{Values: []string{"PORT=" + at, "HOST=0.0.0.0", "UVICORN_HOST=0.0.0.0", "UVICORN_PORT=" + at}}
	}
	return NodeAddition(s.Port)
}

// MemoryOption is what tells the program of a type how much memory its container
// has, in MiB, as the name of a variable and its value. Python needs none.
//
// Go only ends short-lived data in time when it knows the limit. The rest is for
// buffers of the system and of C.
func (s Spec) MemoryOption(limit int64) (name, value string) {
	switch s.Type {
	case "node":
		return "NODE_OPTIONS", NodeMemory(limit)
	case "go":
		return "GOMEMLIMIT", fmt.Sprintf("%dMiB", limit*90/100)
	}
	return "", ""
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
	case "HOME":
		// Node.js looks here for a package that it finds nowhere else.
		if value != "" {
			add(path.Join(value, ".node_modules"), path.Join(value, ".node_libraries"))
		}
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
			// What is in /tmp is gone with the container.
			if elsewhere(l.Path) && !((name == "NODE_COMPILE_CACHE" || name == "HOME") && inside(l.Path, "/tmp")) ||
				slices.ContainsFunc(folders, func(f Folder) bool { return inside(strings.ToLower(l.Path), strings.ToLower(f.Path)) }) {
				return fmt.Errorf("%w: %s", NodeSetting, name)
			}
		}
	}
	return nil
}

// LoadedByVariables does so for each type of site.
func (s Spec) LoadedByVariables(c Candidate, name, value string) (list []Loaded) {
	if s.Type != "go" && s.Type != "python" {
		return c.LoadedByVariables(name, value)
	}
	places := []string{value}
	switch name {
	case "PATH", "GCONV_PATH", "LD_LIBRARY_PATH", "LD_PRELOAD", "LD_AUDIT":
		return c.LoadedByVariables(name, value)
	case "OPENSSL_CONF", "OPENSSL_MODULES", "OPENSSL_ENGINES":
	default:
		if places = pythonLoads(name, value); s.Type != "python" {
			places = nil
		}
	}
	for _, at := range places {
		if at != "" {
			l := loadedFile(at, c.WorkDir())
			l.Name = at
			list = append(list, l)
		}
	}
	return list
}

// TakesVariables does so for each type of site.
func (s Spec) TakesVariables(c Candidate, values []string) error {
	if s.Type != "go" && s.Type != "python" || c.Tree.Start == "" {
		return c.TakesVariables(values)
	}
	folders, err := c.WritableFolders()
	if err != nil {
		return err
	}
	for _, v := range values {
		name, value, _ := strings.Cut(v, "=")
		for _, l := range s.LoadedByVariables(c, name, value) {
			if elsewhere(l.Path) || slices.ContainsFunc(folders, func(f Folder) bool { return inside(strings.ToLower(l.Path), strings.ToLower(f.Path)) }) {
				return fmt.Errorf("%w: %s", ProgramSetting, name)
			}
		}
	}
	return nil
}
