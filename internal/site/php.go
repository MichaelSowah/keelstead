// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The estimate of what a site needs adds these to its threads, all in MiB. The
// server itself had 26 with 2 threads and 46 with 32 in our images. The cache
// is the default of PHP, and /tmp is a small folder in memory.
const (
	PHPServerMemory  = 48
	PHPOpcacheMemory = 128
	PHPTmpMemory     = 32
)

const (
	phpFile      = "keelstead.ini"
	phpFolder    = "/keelstead/php"
	phpTemporary = "/keelstead/tmp"
	cacheMemory  = "opcache.memory_consumption"
	sessionName  = "session.name"
)

// PHPSettings are the limits of PHP and its web server for one version from
// files. Memory and sizes are in MiB, times in seconds.
type PHPSettings struct {
	Threads       int         `json:"threads"`
	ScriptMemory  int         `json:"scriptMemory"`
	ExecutionTime int         `json:"executionTime"`
	InputTime     int         `json:"inputTime"`
	InputVars     int         `json:"inputVars"`
	UploadLimit   int         `json:"uploadLimit"`
	PostLimit     int         `json:"postLimit"`
	OPcache       bool        `json:"opcache"`
	Directives    []Directive `json:"directives"`
}

// Directive is one more setting from AllowedDirectives. Value is a bool, an int
// or a string.
type Directive struct {
	Name  string `json:"name"`
	Value any    `json:"value"`
}

func (d *Directive) UnmarshalJSON(raw []byte) error {
	var wire struct {
		Name  string
		Value json.RawMessage
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return err
	}
	d.Name, d.Value = wire.Name, nil
	var text string
	switch value := string(wire.Value); {
	case value == "true" || value == "false":
		d.Value = value == "true"
	case strings.HasPrefix(value, `"`):
		if err := json.Unmarshal(wire.Value, &text); err != nil {
			return err
		}
		d.Value = text
	default:
		n, err := strconv.Atoi(value)
		if err != nil {
			return errors.New("invalid value of a PHP directive")
		}
		d.Value = n
	}
	return nil
}

// PHPRow is what one setting accepts. Kind is number, switch, choice or text.
type PHPRow struct {
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	Unit    string   `json:"unit,omitempty"`
	Min     *int     `json:"min,omitempty"`
	Max     *int     `json:"max,omitempty"`
	Options []string `json:"options,omitempty"`
	// suffix is how the file of PHP writes the unit.
	suffix string
}

func number(name, unit, suffix string, lowest, highest int) PHPRow {
	return PHPRow{Name: name, Kind: "number", Unit: unit, Min: &lowest, Max: &highest, suffix: suffix}
}

func onOff(name string) PHPRow { return PHPRow{Name: name, Kind: "switch"} }

func choice(name string, options ...string) PHPRow {
	return PHPRow{Name: name, Kind: "choice", Options: options}
}

// timeZones is DateTimeZone::listIdentifiers() of PHP 8.4, 8.5 and 8.6. The lab
// scripts/acceptance/php-settings compares it with the images.
//
//go:embed timezones.txt
var timeZones string

var (
	phpRows = []PHPRow{
		number("threads", "", "", 1, 32),
		number("scriptMemory", "MiB", "M", 32, 2048),
		number("executionTime", "s", "", 1, 900),
		number("inputTime", "s", "", 1, 900),
		number("inputVars", "", "", 100, 100_000),
		number("uploadLimit", "MiB", "M", 1, 1024),
		number("postLimit", "MiB", "M", 2, 2048),
	}
	phpDirectives = []PHPRow{
		onOff("display_errors"), onOff("log_errors"), onOff("short_open_tag"), onOff("opcache.validate_timestamps"),
		onOff("session.cookie_secure"), onOff("session.cookie_httponly"),
		number("error_reporting", "", "", 0, 32767),
		choice("date.timezone", strings.Fields(timeZones)...),
		choice("default_charset", "UTF-8", "ISO-8859-1", "Windows-1252"),
		number("max_file_uploads", "", "", 1, 100),
		number("output_buffering", "", "", 0, 65536),
		number("precision", "", "", -1, 17), number("serialize_precision", "", "", -1, 17),
		number("realpath_cache_size", "KiB", "K", 16, 16384), number("realpath_cache_ttl", "s", "", 0, 86400),
		{Name: sessionName, Kind: "text"},
		number("session.gc_maxlifetime", "s", "", 0, 31_536_000), number("session.cookie_lifetime", "s", "", 0, 31_536_000),
		choice("session.cookie_samesite", "Lax", "Strict", "None"),
		number(cacheMemory, "MiB", "", 16, 512),
		number("opcache.max_accelerated_files", "", "", 1000, 100_000),
		number("opcache.interned_strings_buffer", "MiB", "", 4, 64),
	}
	validSessionName = regexp.MustCompile(`^[A-Za-z0-9]{0,63}[A-Za-z][A-Za-z0-9]{0,63}$`)
)

// PHPRows are the settings that have a field of their own, and
// AllowedDirectives all others. Nothing else can be set, because it could load
// code, change paths or hide errors.
func PHPRows() []PHPRow           { return slices.Clone(phpRows) }
func AllowedDirectives() []PHPRow { return slices.Clone(phpDirectives) }

// DefaultPHP is what a version without saved settings gets from our images.
func DefaultPHP() PHPSettings {
	return PHPSettings{Threads: 2, ScriptMemory: 64, ExecutionTime: 30, InputTime: 60, InputVars: 1000, UploadLimit: 2, PostLimit: 8, OPcache: true, Directives: []Directive{}}
}

// numbers are the values of phpRows, in the same order.
func (v PHPSettings) numbers() []int {
	return []int{v.Threads, v.ScriptMemory, v.ExecutionTime, v.InputTime, v.InputVars, v.UploadLimit, v.PostLimit}
}

// line returns the text of a value in a file of PHP. Only a value on the list
// gets through, so none can add a line, end its quotes or name a variable.
func (r PHPRow) line(value any) (string, bool) {
	switch v := value.(type) {
	case bool:
		return map[bool]string{false: "0", true: "1"}[v], r.Kind == "switch"
	case int:
		return strconv.Itoa(v) + r.suffix, r.Kind == "number" && v >= *r.Min && v <= *r.Max
	case string:
		// Without quotes PHP reads None as an empty value.
		return `"` + v + `"`, r.Kind == "choice" && slices.Contains(r.Options, v) || r.Kind == "text" && validSessionName.MatchString(v)
	}
	return "", false
}

// Valid checks every value against its list.
func (v PHPSettings) Valid() error {
	_, err := v.file()
	return err
}

// file is one line for each setting. It names every value, also a default one,
// so that a php.ini in the project cannot replace it.
func (v PHPSettings) file() (string, error) {
	var out strings.Builder
	names := []string{"", "memory_limit", "max_execution_time", "max_input_time", "max_input_vars", "upload_max_filesize", "post_max_size"}
	for i, n := range v.numbers() {
		text, ok := phpRows[i].line(n)
		if !ok {
			return "", fmt.Errorf("invalid PHP setting %s", phpRows[i].Name)
		}
		if names[i] != "" { // The threads belong to the web server.
			out.WriteString(names[i] + "=" + text + "\n")
		}
	}
	if v.PostLimit <= v.UploadLimit {
		return "", errors.New("the POST limit must be at least 1 MiB more than the upload limit")
	}
	cache, _ := onOff("").line(v.OPcache)
	out.WriteString("upload_tmp_dir=" + phpTemporary + "\nopcache.enable=" + cache + "\n")
	list := v.sorted()
	for i, d := range list {
		at := slices.IndexFunc(phpDirectives, func(r PHPRow) bool { return r.Name == d.Name })
		if at < 0 {
			return "", fmt.Errorf("the PHP directive %q cannot be set here", d.Name)
		}
		text, ok := phpDirectives[at].line(d.Value)
		if !ok || i > 0 && list[i-1].Name == d.Name {
			return "", fmt.Errorf("invalid value of the PHP directive %s", d.Name)
		}
		out.WriteString(d.Name + "=" + text + "\n")
	}
	return out.String(), nil
}

func (v PHPSettings) sorted() []Directive {
	list := append([]Directive{}, v.Directives...)
	slices.SortStableFunc(list, func(a, b Directive) int { return cmp.Compare(a.Name, b.Name) })
	return list
}

// Encode returns the one text for these settings, whatever the order of the
// directives. A version keeps this text.
func (v PHPSettings) Encode() string {
	v.Directives = v.sorted()
	b, _ := json.Marshal(v)
	return string(b)
}

// ReadPHP reads the text of a version and checks all of it again. No text means
// the defaults of the image.
func ReadPHP(text string) (PHPSettings, error) {
	if text == "" {
		return DefaultPHP(), nil
	}
	var v PHPSettings
	if err := json.Unmarshal([]byte(text), &v); err != nil || v.Encode() != text {
		return v, errors.New("invalid PHP settings of a version")
	}
	return v, v.Valid()
}

// PHP is what the version in this record runs with.
func (c Candidate) PHP() (PHPSettings, error) { return ReadPHP(c.Tree.PHP) }

// MemoryMiB is what the site needs if every thread uses its limit. Scripts
// rarely do, so more than the site has is a warning and no refusal.
func (v PHPSettings) MemoryMiB() int64 {
	cache := 0
	if v.OPcache {
		cache = PHPOpcacheMemory
		for _, d := range v.Directives {
			if n, ok := d.Value.(int); ok && d.Name == cacheMemory {
				cache = n
			}
		}
	}
	return int64(PHPServerMemory + cache + v.Threads*v.ScriptMemory + PHPTmpMemory)
}

// UploadSpace is the disk that uploads can use at one time, in bytes: each
// thread can be reading a request of the largest size.
func (v PHPSettings) UploadSpace() uint64 { return uint64(v.Threads) * uint64(v.PostLimit) << 20 }

// Addition is what the containers of a version get for these settings: one file
// that PHP reads after its own, on the web and on the command line, the threads
// of the web server and a folder on the disk for uploads. PHP does not read a
// .user.ini here, and reads a php.ini of the project before this file.
func (v PHPSettings) Addition() (Addition, error) {
	text, err := v.file()
	if err != nil {
		return Addition{}, err
	}
	return Addition{Name: phpFile, Folder: phpFolder, Text: []byte(text), Temporary: phpTemporary,
		Values: []string{"PHP_INI_SCAN_DIR=:" + phpFolder, "FRANKENPHP_CONFIG=num_threads " + strconv.Itoa(v.Threads)}}, nil
}

// Inherit gives new files on this site the PHP settings of the version online,
// or its start command.
// A repeated version keeps its own, also if it has none.
func (s Site) Inherit(r Release) Release {
	if !r.repeated && r.Tree.Files != "" && r.Tree.PHP == "" {
		r.Tree.PHP = s.Active.Tree.PHP
	}
	if !r.repeated && r.Tree.Files != "" && r.Tree.Start == "" {
		r.Tree.Start = s.Active.Tree.Start
	}
	return r
}
