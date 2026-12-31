// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"github.com/keelstead/keelstead/internal/program"
	"github.com/keelstead/keelstead/internal/site"
)

var (
	errRuntime    = errors.New("could not verify application runtime")
	ErrPHPVersion = errors.New("require FrankenPHP with PHP 8.4, 8.5 or 8.6")
	ErrNoPostgres = errors.New("managed PostgreSQL requires pdo_pgsql")
	ErrNoMySQL    = errors.New("managed MySQL requires pdo_mysql")
)
var goVersion = regexp.MustCompile(`^go[0-9]+\.[0-9]+(?:\.[0-9]+)?(?:rc[0-9]+)?$`)
var frankenVersion = regexp.MustCompile(`^FrankenPHP (v[0-9]+\.[0-9]+\.[0-9]+) PHP (8\.[456]\.[0-9]+)\b`)
var extension = regexp.MustCompile(`^[A-Za-z0-9_ -]{1,64}$`)

func (d *Docker) Runtime(ctx context.Context, s site.Site) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	r, err := d.api.ContainerInspect(ctx, s.Candidate.ContainerID, client.ContainerInspectOptions{})
	if err != nil {
		return "", errRuntime
	}
	if _, err = runtimeState(s, r.Container); err != nil {
		return "", err
	}
	switch s.Type {
	case "node":
		// Entrypoints may be init processes. Probe only the agreed executable.
		version, err := d.probe(ctx, r.Container.ID, "/usr/local/bin/node", "--version")
		if err != nil {
			return "", fmt.Errorf("Node.js probe /usr/local/bin/node --version failed: %w", err)
		}
		runtime := "Node.js " + string(version)
		if !site.ValidNodeRuntime(runtime) {
			return "", errors.New("require a stable Node.js 24 or 26 version")
		}
		return runtime, nil
	case "python":
		var err error
		for _, program := range []string{"/usr/local/bin/python3", "/usr/bin/python3"} {
			version, e := d.probe(ctx, r.Container.ID, program, "--version")
			if runtime := string(version); e == nil && site.ValidPythonRuntime(runtime) {
				return runtime, nil
			}
			err = errors.Join(err, e)
		}
		return "", errors.Join(errors.New("require Python 3 as /usr/local/bin/python3 or /usr/bin/python3"), err)
	case "go":
		if s.Candidate.FromFiles() {
			return programRuntime(r.Container)
		}
		executable := r.Container.Path
		if !path.IsAbs(executable) {
			return "", errors.New("Go image needs an absolute executable entrypoint")
		}
		src, err := d.api.CopyFromContainer(ctx, r.Container.ID, client.CopyFromContainerOptions{SourcePath: executable})
		if err != nil {
			return "", errRuntime
		}
		defer src.Content.Close()
		tr := tar.NewReader(src.Content)
		h, err := tr.Next()
		if err != nil || h.Typeflag != tar.TypeReg || h.Size > 128<<20 {
			return "", errRuntime
		}
		data := make([]byte, h.Size)
		if _, err = io.ReadFull(tr, data); err != nil {
			return "", errRuntime
		}
		version, err := goProgram(bytes.NewReader(data))
		if err == nil && version == "" {
			err = errors.New("Go build information missing from entrypoint")
		}
		return version, err
	case "php":
		info, err := d.probe(ctx, r.Container.ID, "frankenphp", "version")
		if err != nil {
			return "", err
		}
		const script = `echo json_encode([PHP_VERSION,get_loaded_extensions()]);`
		cli, err := d.probe(ctx, r.Container.ID, "php", "-r", script)
		if err != nil {
			return "", err
		}
		web, err := d.probe(ctx, r.Container.ID, "frankenphp", "php-cli", "-r", script)
		if err != nil {
			return "", err
		}
		return phpRuntime(info, cli, web, s)
	}
	return "", errRuntime
}

// goProgram reads the version of Go that made a program. It is empty for any
// other program.
func goProgram(file io.ReaderAt) (string, error) {
	bi := program.GoInfo(file)
	if bi == nil || !goVersion.MatchString(bi.GoVersion) {
		return "", nil
	}
	for _, v := range bi.Settings {
		if v.Key == "GOOS" && v.Value != target.OS || v.Key == "GOARCH" && v.Value != target.Architecture {
			return "", errRuntime
		}
	}
	return bi.GoVersion, nil
}

// programRuntime reads the program that a version from files starts. It is in
// the read-only project on this server, so nothing runs for it.
func programRuntime(c container.InspectResponse) (string, error) {
	name := c.Path
	if !path.IsAbs(name) && c.Config != nil {
		name = path.Join(c.Config.WorkingDir, name)
	}
	name = path.Clean(name)
	missing := errors.New("the start command does not name a program of these files")
	if i, _, ok := projectFile(c, name); !ok || i == nil {
		return "", missing
	}
	at := slices.IndexFunc(c.Mounts, func(m container.MountPoint) bool { return m.Destination == site.ProjectFolder })
	root, err := os.OpenRoot(c.Mounts[at].Source)
	if err != nil {
		return "", errRuntime
	}
	defer root.Close()
	// It follows a link, but never out of the project.
	name = strings.TrimPrefix(name, site.ProjectFolder+"/")
	if i, err := root.Stat(name); err != nil || !i.Mode().IsRegular() {
		return "", missing
	}
	f, err := root.Open(name)
	if err != nil {
		return "", errRuntime
	}
	defer f.Close()
	version, err := goProgram(f)
	if err == nil && version == "" {
		version = site.OtherProgram
	}
	return version, err
}

func phpRuntime(info, cli, web []byte, s site.Site) (string, error) {
	match := frankenVersion.FindSubmatch(info)
	if match == nil {
		return "", ErrPHPVersion
	}
	var common []string
	for i, data := range [][]byte{cli, web} {
		var version string
		var ext []string
		fields := []any{&version, &ext}
		if json.Unmarshal(data, &fields) != nil || version != string(match[2]) || len(ext) == 0 {
			return "", errRuntime
		}
		for _, e := range ext {
			if !extension.MatchString(e) {
				return "", errRuntime
			}
		}
		if i == 0 {
			common = ext
		} else {
			common = slices.DeleteFunc(common, func(e string) bool { return !slices.Contains(ext, e) })
		}
	}
	for _, required := range []string{"Core", "json"} {
		if !slices.Contains(common, required) {
			return "", errors.New("missing required PHP extension")
		}
	}
	for _, d := range s.Databases() {
		if s.Candidate.Config < d.Config || d.State == site.DatabaseRemoving {
			continue
		}
		if err := HasDriver(common, d.Engine); err != nil {
			return "", err
		}
	}
	slices.Sort(common)
	return fmt.Sprintf("FrankenPHP %s PHP %s extensions %s", match[1], match[2], strings.Join(common, ",")), nil
}

// HasDriver looks for the PHP extension that opens a database.
func HasDriver(extensions []string, engine string) error {
	if engine == site.MySQL {
		if !slices.Contains(extensions, "pdo_mysql") {
			return ErrNoMySQL
		}
	} else if !slices.Contains(extensions, "pdo_pgsql") {
		return ErrNoPostgres
	}
	return nil
}

// RecordedExtensions reads the list that Runtime made. It is nil for anything
// but PHP.
func RecordedExtensions(runtime string) []string {
	if !strings.HasPrefix(runtime, "FrankenPHP ") {
		return nil
	}
	_, list, _ := strings.Cut(runtime, " extensions ")
	return strings.Split(list, ",")
}

// Only fixed, read-only metadata probes run in a web container.
func (d *Docker) probe(ctx context.Context, id string, args ...string) ([]byte, error) {
	job, err := d.api.ExecCreate(ctx, id, client.ExecCreateOptions{Cmd: args, AttachStdout: true, User: "65532:65532"})
	if err != nil {
		return nil, errRuntime
	}
	res, err := d.api.ExecAttach(ctx, job.ID, client.ExecAttachOptions{})
	if err != nil {
		return nil, errRuntime
	}
	defer res.Close()
	stop := context.AfterFunc(ctx, func() { res.Conn.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	if res.Conn.SetReadDeadline(deadline) != nil {
		return nil, errRuntime
	}
	var buf bytes.Buffer
	stream := &io.LimitedReader{R: res.Reader, N: 32768}
	_, err = stdcopy.StdCopy(&buf, io.Discard, stream)
	if err != nil || stream.N == 0 {
		return nil, errRuntime
	}
	status, err := d.api.ExecInspect(ctx, job.ID, client.ExecInspectOptions{})
	if err != nil || status.Running || status.ExitCode != 0 {
		return nil, errRuntime
	}
	return bytes.TrimSpace(buf.Bytes()), nil
}
