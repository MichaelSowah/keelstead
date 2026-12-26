// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"time"
)

// A file that is larger than one answer goes in parts, on a socket of its own.
// Every part is a short request. The other socket and all other addresses keep
// their limits.
const (
	Parts    = ControlDir + "/parts.sock"
	PartSize = 1 << 20
	// PartDeadline stays below the 60 seconds after which Caddy ends any
	// request of the management address, see routing.privateOptions.
	PartDeadline = 50 * time.Second
	partSlots    = 4
)

var partNumber = regexp.MustCompile(`^(0|[1-9][0-9]{0,5})$`)

// Part says how many bytes of a file follow the answer.
type Part struct {
	Size  int64
	Total int64
}

func (p *Part) valid() bool {
	return p != nil && p.Size > 0 && p.Size <= PartSize && p.Size <= p.Total
}

// PartHandler decides on one part. The file is read only after a
// "database_part" answer, and closed afterwards.
type PartHandler func(context.Context, Request) (Response, io.ReadCloser)

// readLine reads one JSON value on a line of at most MaxFrame bytes.
func readLine(in *bufio.Reader, v any) error {
	line, err := in.ReadSlice('\n')
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func respondPart(ctx context.Context, c *net.UnixConn, version string, handle PartHandler) {
	defer c.Close()
	// Nobody waits for a slow reader when the agent or the dashboard stops.
	defer context.AfterFunc(ctx, func() { c.Close() })()
	begin := time.Now()
	_ = c.SetDeadline(begin.Add(Deadline))
	in := bufio.NewReaderSize(c, MaxFrame)
	var h hello
	err := readLine(in, &h)
	if err == bufio.ErrBufferFull || err == io.EOF {
		return
	}
	enc := json.NewEncoder(c)
	if err != nil || h.Protocol != Protocol || h.Version != version || h.Request == nil {
		_ = enc.Encode(Response{Code: "incompatible"})
		return
	}
	short, cancel := context.WithDeadline(ctx, begin.Add(Deadline))
	res, file := handle(short, *h.Request)
	cancel()
	if file != nil {
		defer file.Close()
	}
	if res.Code != "database_part" || !res.Part.valid() || file == nil {
		if res.Code == "database_part" {
			res = Response{Code: "unavailable", ID: res.ID}
		}
		_ = enc.Encode(res)
		return
	}
	_ = c.SetDeadline(begin.Add(PartDeadline))
	if enc.Encode(res) == nil {
		_, _ = io.CopyN(c, file, res.Part.Size)
	}
}

// relayPart asks the agent for one part and passes it on without holding it.
// It reports false when the answer is a refusal that is still to be sent.
func relayPart(u *net.UnixConn, version string, w http.ResponseWriter, req *Request) (Response, bool) {
	failure := Response{Code: "unavailable"}
	begin := time.Now()
	if u.SetDeadline(begin.Add(PartDeadline)) != nil || json.NewEncoder(u).Encode(hello{Protocol, version, req}) != nil {
		return failure, false
	}
	in := bufio.NewReaderSize(u, MaxFrame)
	var res Response
	if readLine(in, &res) != nil {
		return failure, false
	}
	if res.Code != "database_part" {
		return res, false
	}
	if !res.Part.valid() {
		return failure, false
	}
	_ = http.NewResponseController(w).SetWriteDeadline(begin.Add(PartDeadline))
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Length", strconv.FormatInt(res.Part.Size, 10))
	h.Set("X-Keelstead-Size", strconv.FormatInt(res.Part.Total, 10))
	// A shorter copy than announced ends the connection, so the browser sees
	// a failed request and asks again.
	_, _ = io.CopyN(w, in, res.Part.Size)
	return res, true
}
