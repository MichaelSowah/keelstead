// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package mysql

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/database"
	"github.com/keelstead/keelstead/internal/helper"
	"github.com/keelstead/keelstead/internal/site"
)

// Export writes a copy into f through to, like Dump. Whoever has it can import
// it into a database with any name, so nothing in it names this one. What
// cannot go without the name is a *database.Obstacle. The definitions are
// checked alone first, so that nobody waits for the rows before that answer.
func Export(ctx context.Context, d site.Database, f *os.File, to io.Writer) error {
	if valid(d) != nil || d.State != "complete" {
		return errors.New("finish database provisioning before export")
	}
	var at time.Time
	for _, definitions := range []bool{true, false} {
		out := to
		if definitions {
			out = io.Discard
		}
		if err := take(ctx, d, &at, out, true, definitions); err != nil {
			return err
		}
	}
	return checkCopy(ctx, f)
}

func rewriteExport(ctx context.Context, to io.Writer, from io.Reader, defaults string) error {
	r, w := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := rewrite(w, from, defaults)
		w.CloseWithError(err)
		done <- err
	}()
	err := unname(to, r, func(name string) (bool, error) { return builtIn(ctx, name) })
	r.CloseWithError(err)
	if err == nil {
		return <-done
	}
	// The caller stops mysqldump, and with it the other half.
	return err
}

var plainName = regexp.MustCompile(`^[a-z0-9_$]+$`)

// nativeFunction is how MySQL refuses one of its own functions: with the wrong
// number or kind of values, or because only the server may use it.
var nativeFunction = regexp.MustCompile(`ERROR (1582|1583|3566) `)

// builtIn reports whether MySQL itself, or a library in it, has a function with
// this name. Only then it does not ask for a database to look in. Nothing runs.
func builtIn(ctx context.Context, name string) (known bool, err error) {
	if !plainName.MatchString(name) {
		return false, nil
	}
	err = timed(ctx, "administrative query", database.AdminLimit, func(ctx context.Context) error {
		cmd := helper.Command(ctx, client, options("root")...)
		cmd.Env = environment("")
		cmd.Stdin = strings.NewReader("PREPARE it FROM 'SELECT " + quoted(name) + "()';")
		var problem bytes.Buffer
		cmd.Stderr = &problem
		failed := cmd.Run()
		switch text := problem.String(); {
		case failed == nil || nativeFunction.MatchString(text):
			known = true
		case !strings.Contains(text, "ERROR 1046 "):
			return errors.New("MySQL operation failed")
		}
		return nil
	})
	return known, err
}
