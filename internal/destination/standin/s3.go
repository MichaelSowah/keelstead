// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

// Package standin plays the other side of a destination in tests: a bucket that
// checks every signature itself, an SFTP server and a WebDAV collection. None of
// them uses code of the package destination.
package standin

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Bucket is one bucket of an S3 provider. Change its fields only under Lock.
type Bucket struct {
	sync.Mutex
	*httptest.Server
	Name, Region, AccessKey, SecretKey string
	Files                              map[string][]byte
	// Uploads are the parts of each upload that did not end yet.
	Uploads map[string]map[int][]byte
	// Forbidden are methods without a right.
	Forbidden map[string]bool
	// NoConditions answers "not implemented" to a request with a condition.
	NoConditions bool
	// HidesMissing says "denied" for a file that is not there.
	HidesMissing bool
	// Room is how many bytes fit, or 0 without an end.
	Room int
	// CutPart breaks the connection in the middle of this part, every time.
	CutPart int
	// Spoil changes what comes back.
	Spoil bool
	// Redirect sends everybody elsewhere.
	Redirect string
	// Seen are the requests, and Bad what was wrong with a signature.
	Seen []string
	Bad  []string
	next int
}

func NewBucket(t testing.TB) *Bucket {
	b := &Bucket{Name: "backups", Region: "eu-west-1", AccessKey: "AKIDSTANDIN", SecretKey: "stand/in+SECRET", Files: map[string][]byte{}, Uploads: map[string]map[int][]byte{}, Forbidden: map[string]bool{}}
	b.Server = httptest.NewUnstartedServer(http.HandlerFunc(b.serve))
	b.Server.Config.ErrorLog = quiet
	b.Server.StartTLS()
	t.Cleanup(b.Server.Close)
	return b
}

// Host is the endpoint for the form.
func (b *Bucket) Host() string { return strings.TrimPrefix(b.URL, "https://") }

// Keys lists the names of all files.
func (b *Bucket) Keys() []string {
	b.Lock()
	defer b.Unlock()
	return slices.Sorted(maps.Keys(b.Files))
}

func refuse(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(status)
	fmt.Fprintf(w, "<?xml version=\"1.0\"?><Error><Code>%s</Code><Message>secret detail of the provider</Message></Error>", code)
}

func digest(data []byte) string { s := sha256.Sum256(data); return hex.EncodeToString(s[:]) }

func keyed(key []byte, text string) []byte {
	h := hmac.New(sha256.New, key)
	io.WriteString(h, text)
	return h.Sum(nil)
}

// signature works out what the client had to send, from the request as it came.
func (b *Bucket) signature(r *http.Request, body []byte) string {
	fields := map[string]string{}
	scheme, rest, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	for _, f := range strings.Split(rest, ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(f), "=")
		fields[k] = v
	}
	stamp := r.Header.Get("X-Amz-Date")
	at, err := time.Parse("20060102T150405Z", stamp)
	if scheme != "AWS4-HMAC-SHA256" || err != nil || time.Since(at).Abs() > 15*time.Minute {
		return "scheme or date"
	}
	scope := stamp[:8] + "/" + b.Region + "/s3/aws4_request"
	if fields["Credential"] != b.AccessKey+"/"+scope {
		return "credential"
	}
	if r.Header.Get("X-Amz-Content-Sha256") != digest(body) {
		return "body"
	}
	signed := strings.Split(fields["SignedHeaders"], ";")
	if !slices.IsSorted(signed) || !slices.Contains(signed, "host") {
		return "signed headers"
	}
	for name := range r.Header {
		if name = strings.ToLower(name); (strings.HasPrefix(name, "x-amz-") || name == "if-none-match") && !slices.Contains(signed, name) {
			return "unsigned " + name
		}
	}
	var lines []string
	for _, name := range signed {
		value := r.Header.Get(name)
		if name == "host" {
			value = r.Host
		}
		lines = append(lines, name+":"+value+"\n")
	}
	path, search, _ := strings.Cut(r.RequestURI, "?")
	pairs := strings.Split(search, "&")
	slices.Sort(pairs)
	request := r.Method + "\n" + path + "\n" + strings.Join(pairs, "&") + "\n" + strings.Join(lines, "") + "\n" + fields["SignedHeaders"] + "\n" + digest(body)
	key := keyed(keyed(keyed(keyed([]byte("AWS4"+b.SecretKey), stamp[:8]), b.Region), "s3"), "aws4_request")
	if hex.EncodeToString(keyed(key, "AWS4-HMAC-SHA256\n"+stamp+"\n"+scope+"\n"+digest([]byte(request)))) != fields["Signature"] {
		return "signature"
	}
	return ""
}

func (b *Bucket) used() (n int) {
	for _, f := range b.Files {
		n += len(f)
	}
	for _, u := range b.Uploads {
		for _, p := range u {
			n += len(p)
		}
	}
	return
}

func (b *Bucket) serve(w http.ResponseWriter, r *http.Request) {
	b.Lock()
	cut := b.CutPart
	b.Unlock()
	values, _ := url.ParseQuery(r.URL.RawQuery)
	number, _ := strconv.Atoi(values.Get("partNumber"))
	if cut > 0 && number == cut {
		_, _ = io.CopyN(io.Discard, r.Body, r.ContentLength/2)
		b.Lock()
		b.Seen = append(b.Seen, "CUT")
		b.Unlock()
		panic(http.ErrAbortHandler)
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return
	}
	b.Lock()
	defer b.Unlock()
	b.Seen = append(b.Seen, r.Method+" "+r.URL.Path)
	if bad := b.signature(r, body); bad != "" {
		b.Bad = append(b.Bad, bad)
		refuse(w, 403, "SignatureDoesNotMatch")
		return
	}
	key, ours := strings.CutPrefix(r.URL.Path, "/"+b.Name+"/")
	file, found := b.Files[key]
	upload, known := b.Uploads[values.Get("uploadId")]
	conditional := r.Header.Get("If-None-Match") != ""
	switch {
	case b.Redirect != "":
		w.Header().Set("Location", b.Redirect)
		refuse(w, 307, "TemporaryRedirect")
	case !ours:
		refuse(w, 404, "NoSuchBucket")
	case b.Forbidden[r.Method]:
		refuse(w, 403, "AccessDenied")
	case conditional && b.NoConditions:
		refuse(w, 501, "NotImplemented")
	case values.Has("uploadId") && !known:
		refuse(w, 404, "NoSuchUpload")
	case (r.Method == "PUT" || r.Method == "POST") && b.Room > 0 && b.used()+len(body) > b.Room:
		refuse(w, 403, "QuotaExceeded")
	case r.Method == "GET" && !found && b.HidesMissing:
		refuse(w, 403, "AccessDenied")
	case r.Method == "GET" && !found:
		refuse(w, 404, "NoSuchKey")
	case r.Method == "GET":
		if file = slices.Clone(file); b.Spoil {
			file[len(file)/2]++
		}
		_, _ = w.Write(file)
	case r.Method == "POST" && values.Has("uploads"):
		b.next++
		id := "upload/" + strconv.Itoa(b.next) + "+="
		b.Uploads[id] = map[int][]byte{}
		fmt.Fprintf(w, "<InitiateMultipartUploadResult><UploadId>%s</UploadId></InitiateMultipartUploadResult>", id)
	case r.Method == "PUT" && known:
		upload[number] = body
		w.Header().Set("ETag", `"`+digest(body)[:32]+`"`)
	case r.Method == "DELETE" && known:
		delete(b.Uploads, values.Get("uploadId"))
		w.WriteHeader(204)
	case conditional && found:
		refuse(w, 412, "PreconditionFailed")
	case r.Method == "POST" && known:
		b.complete(w, key, values.Get("uploadId"), body)
	case r.Method == "PUT":
		b.Files[key] = body
	case r.Method == "DELETE":
		delete(b.Files, key)
		w.WriteHeader(204)
	default:
		refuse(w, 400, "InvalidRequest")
	}
}

func (b *Bucket) complete(w http.ResponseWriter, key, id string, body []byte) {
	var list struct {
		Part []struct {
			PartNumber int
			ETag       string
		}
	}
	// As with the real one, the good status comes before the work.
	w.WriteHeader(200)
	if xml.Unmarshal(body, &list) != nil || len(list.Part) != len(b.Uploads[id]) {
		fmt.Fprint(w, "<Error><Code>InvalidPart</Code></Error>")
		return
	}
	var all []byte
	for i, p := range list.Part {
		data := b.Uploads[id][p.PartNumber]
		if p.PartNumber != i+1 || p.ETag != `"`+digest(data)[:32]+`"` {
			fmt.Fprint(w, "<Error><Code>InvalidPart</Code></Error>")
			return
		}
		all = append(all, data...)
	}
	b.Files[key] = all
	delete(b.Uploads, id)
	fmt.Fprint(w, "<CompleteMultipartUploadResult><ETag>x</ETag></CompleteMultipartUploadResult>")
}
