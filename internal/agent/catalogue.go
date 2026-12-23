// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/management"
)

type catalogueReader interface {
	ManagementCatalogue(context.Context, string, int) ([]management.CatalogueRow, string, string, error)
	ManagementBackupCapacity(context.Context) (management.BackupCapacity, error)
}

var errCatalogueInput = errors.New("invalid catalogue input")

const catalogueSize = 25

func (a *authenticator) catalogueRead(ctx context.Context, r management.Request, h managementReader, session [32]byte) (out management.Response, err error) {
	keep, ok := r.CatalogueInput()
	if !ok {
		return out, errCatalogueInput
	}
	reader, ok := h.(catalogueReader)
	if !ok {
		return out, errors.New("catalogue unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if r.Action == "backup_capacity" {
		capacity, e := reader.ManagementBackupCapacity(ctx)
		if e != nil {
			return out, e
		}
		out.BackupCapacity = &capacity
		return out, ctx.Err()
	}
	rows, identity, destination, e := reader.ManagementCatalogue(ctx, r.Target, keep)
	if e != nil {
		return out, e
	}
	hash := sha256.New()
	enc := json.NewEncoder(hash)
	if e = enc.Encode([]string{base64.RawURLEncoding.EncodeToString(session[:]), identity, r.Action, r.Target, r.View, destination}); e != nil {
		return out, e
	}
	if e = enc.Encode(rows); e != nil {
		return out, e
	}
	snapshot := hash.Sum(nil)
	cursor := func(i int) string {
		offset := strconv.Itoa(i)
		return offset + "." + base64.RawURLEncoding.EncodeToString(a.s.mac("catalogue/v1/"+offset, snapshot))
	}
	start := 0
	if r.Cursor != "" {
		raw, _, _ := strings.Cut(r.Cursor, ".")
		start, e = strconv.Atoi(raw)
		if e != nil || start < catalogueSize || start%catalogueSize != 0 || start >= len(rows) || !hmac.Equal([]byte(r.Cursor), []byte(cursor(start))) {
			return out, errCatalogueInput
		}
	}
	end := min(len(rows), start+catalogueSize)
	page := &management.CataloguePage{Total: len(rows), Destination: destination, Items: append([]management.CatalogueRow{}, rows[start:end]...)}
	if end < len(rows) {
		page.NextCursor = cursor(end)
	}
	out.Catalogue = page
	// Allow for the control envelope, request ID and session expiry.
	if b, e := json.Marshal(page); e != nil || len(b) > management.MaxFrame-512 {
		return management.Response{}, errors.New("catalogue exceeds budget")
	}
	return out, ctx.Err()
}
