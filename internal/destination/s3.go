// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package destination

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// A file over partsFrom goes in parts, so that a break costs one part and not
// hours. A provider takes at most mostParts, all but the last of one size.
var (
	partsFrom int64 = 256 << 20
	partSize  int64 = 64 << 20
	retryWait       = 2 * time.Second
)

const mostParts = 10000

// bucket uses the address https://ENDPOINT/BUCKET/KEY, which every provider knows.
type bucket struct {
	host, prefix, region, accessKey, secretKey string
	client                                     *http.Client
}

func newS3(s Settings, c Secret) (Store, error) {
	host, ok := endpoint(s.Endpoint)
	if !ok {
		return nil, Invalid("Endpoint")
	}
	prefix := "/" + s.Bucket + "/"
	if folder := strings.Trim(s.Folder, "/"); folder != "" {
		prefix += folder + "/"
	}
	return &bucket{host, prefix, s.Region, c.AccessKey, c.SecretKey, newClient()}, nil
}

func (b *bucket) Close() { b.client.CloseIdleConnections() }

// call is one request about one key.
type call struct {
	method, name string
	query        map[string]string
	body         io.Reader
	size         int64
	sum          string
	// fresh asks the provider to refuse if the key exists.
	fresh bool
}

func (b *bucket) send(ctx context.Context, c call) (*http.Response, error) {
	if c.sum == "" {
		c.sum = emptySum
	}
	path := b.prefix + c.name
	u := &url.URL{Scheme: "https", Host: b.host, Path: path, RawPath: escape(path, true), RawQuery: query(c.query)}
	req := &http.Request{Method: c.method, URL: u, Host: b.host, Header: http.Header{}, ContentLength: c.size}
	if c.body != nil {
		req.Body = io.NopCloser(c.body)
	}
	if c.fresh {
		req.Header.Set("If-None-Match", "*")
	}
	sign(req, b.accessKey, b.secretKey, b.region, c.sum, time.Now())
	res, err := do(ctx, b.client, req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode/100 == 2 {
		return res, nil
	}
	defer res.Body.Close()
	return nil, answer(res)
}

// problem is the fixed part of an error answer.
type problem struct {
	XMLName xml.Name `xml:"Error"`
	Code    string   `xml:"Code"`
}

var errUnsupported = errors.New("the provider does not know this request")
var errNoUpload = errors.New("the provider does not know this upload")

var codes = map[string]error{
	"AccessDenied": Denied, "AllAccessDisabled": Denied, "InvalidAccessKeyId": Denied, "SignatureDoesNotMatch": Denied, "Unauthorized": Denied,
	"NoSuchBucket": NoFolder, "NoSuchKey": errMissing, "NoSuchUpload": errNoUpload, "PreconditionFailed": errExists, "NotImplemented": errUnsupported,
	"PermanentRedirect": Region, "TemporaryRedirect": Region, "AuthorizationHeaderMalformed": Region, "IllegalLocationConstraintException": Region,
	"RequestTimeTooSkewed": Clock, "QuotaExceeded": Full, "InsufficientStorage": Full, "XMinioStorageFull": Full, "XMinioAdminBucketQuotaExceeded": Full, "ServiceQuotaExceeded": Full,
	"SlowDown": Failing, "InternalError": Failing, "ServiceUnavailable": Failing, "ConditionalRequestConflict": Failing, "RequestTimeout": Interrupted,
	"BadDigest": Changed, "XAmzContentSHA256Mismatch": Changed, "InvalidPart": Changed,
}

// answer reads only the code of a refusal, and only if it is a known one.
func answer(res *http.Response) error {
	var p problem
	data, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if xml.Unmarshal(data, &p) == nil {
		if err, known := codes[p.Code]; known {
			return err
		}
	}
	if res.StatusCode == 501 {
		return errUnsupported
	}
	return plainStatus(res.StatusCode)
}

func (b *bucket) open(ctx context.Context, name string) (io.ReadCloser, error) {
	res, err := b.send(ctx, call{method: "GET", name: name})
	if err != nil {
		return nil, err
	}
	return res.Body, nil
}

func (b *bucket) remove(ctx context.Context, name string) error {
	return b.quiet(ctx, call{method: "DELETE", name: name}, errMissing)
}

// quiet sends a request whose answer has nothing of interest. One refusal counts
// as done.
func (b *bucket) quiet(ctx context.Context, c call, fine error) error {
	res, err := b.send(ctx, c)
	if errors.Is(err, fine) {
		return nil
	}
	if err != nil {
		return public(err)
	}
	return res.Body.Close()
}

// public hides the errors that only this file understands.
func public(err error) error {
	if errors.Is(err, errUnsupported) || errors.Is(err, errNoUpload) {
		return Refused
	}
	return err
}

// again says whether the same request may work a moment later.
func again(err error) bool { return err == Failing || err == Interrupted || err == Unreachable }

// retry sends a request up to three times. Make builds it anew, with its body at
// the beginning.
func (b *bucket) retry(ctx context.Context, make func() call) (res *http.Response, err error) {
	for n := range 3 {
		if n > 0 {
			select {
			case <-ctx.Done():
				return nil, Interrupted
			case <-time.After(time.Duration(n) * retryWait):
			}
		}
		if res, err = b.send(ctx, make()); err == nil || !again(err) || ctx.Err() != nil {
			return
		}
	}
	return
}

// fresh sends a request that must not overwrite. A provider that does not know
// the condition gets the request without it, as the caller has looked before.
func (b *bucket) fresh(ctx context.Context, make func() call) (*http.Response, error) {
	res, err := b.retry(ctx, func() call { c := make(); c.fresh = true; return c })
	if errors.Is(err, errUnsupported) {
		res, err = b.retry(ctx, make)
	}
	return res, err
}

func (b *bucket) put(ctx context.Context, o object) error {
	if o.size > partsFrom {
		return public(b.putParts(ctx, o))
	}
	res, err := b.fresh(ctx, func() call {
		return call{method: "PUT", name: o.name, body: io.NewSectionReader(o.src, 0, o.size), size: o.size, sum: o.sum}
	})
	if err != nil {
		return public(err)
	}
	return res.Body.Close()
}

type part struct {
	PartNumber int
	ETag       string
}

// sizeOfParts keeps a very large file within the number of parts.
func sizeOfParts(size int64) int64 {
	each := partSize
	for (size+each-1)/each > mostParts {
		each *= 2
	}
	return each
}

func (b *bucket) putParts(ctx context.Context, o object) (err error) {
	res, err := b.retry(ctx, func() call {
		return call{method: "POST", name: o.name, query: map[string]string{"uploads": ""}}
	})
	if err != nil {
		return err
	}
	var begun struct {
		UploadID string `xml:"UploadId"`
	}
	if err = decode(res, &begun); err != nil || begun.UploadID == "" || len(begun.UploadID) > 2048 {
		return Refused
	}
	// The parts cost money until somebody ends the upload. It is ended here also
	// when the transfer was cancelled, and after a crash by its saved number.
	defer func() {
		if err != nil {
			clean, stop := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
			defer stop()
			_ = b.abandon(clean, o.name, begun.UploadID)
		}
	}()
	if o.started != nil {
		if err = o.started(begun.UploadID); err != nil {
			return err
		}
	}
	var parts []part
	each := sizeOfParts(o.size)
	for at := int64(0); at < o.size; at += each {
		p, err := b.putPart(ctx, o, begun.UploadID, len(parts)+1, at, min(each, o.size-at))
		if err != nil {
			return err
		}
		parts = append(parts, p)
	}
	return b.finish(ctx, o.name, begun.UploadID, parts)
}

func (b *bucket) putPart(ctx context.Context, o object, upload string, number int, at, size int64) (part, error) {
	h := sha256.New()
	if n, err := io.Copy(h, io.NewSectionReader(o.src, at, size)); err != nil || n != size {
		return part{}, errors.New("cannot read the backup")
	}
	sum := hex.EncodeToString(h.Sum(nil))
	res, err := b.retry(ctx, func() call {
		return call{method: "PUT", name: o.name, query: map[string]string{"partNumber": strconv.Itoa(number), "uploadId": upload},
			body: io.NewSectionReader(o.src, at, size), size: size, sum: sum}
	})
	if err != nil {
		return part{}, err
	}
	defer res.Body.Close()
	tag := res.Header.Get("ETag")
	if tag == "" || len(tag) > 256 {
		return part{}, Refused
	}
	return part{number, tag}, nil
}

func (b *bucket) finish(ctx context.Context, name, upload string, parts []part) error {
	body, err := xml.Marshal(struct {
		XMLName xml.Name `xml:"http://s3.amazonaws.com/doc/2006-03-01/ CompleteMultipartUpload"`
		Part    []part
	}{Part: parts})
	if err != nil {
		return err
	}
	sum := sha256.Sum256(body)
	res, err := b.fresh(ctx, func() call {
		return call{method: "POST", name: name, query: map[string]string{"uploadId": upload}, body: bytes.NewReader(body), size: int64(len(body)), sum: hex.EncodeToString(sum[:])}
	})
	if errors.Is(err, errNoUpload) {
		// The answer to the first try was lost. Reading the file back decides.
		return nil
	}
	if err != nil {
		return err
	}
	// The status is sent before the parts are put together, so a refusal can be
	// in the body of a good answer.
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if err != nil {
		return Interrupted
	}
	var p problem
	if xml.Unmarshal(data, &p) == nil {
		if err, known := codes[p.Code]; known {
			return err
		}
		return Refused
	}
	return nil
}

func decode(res *http.Response, into any) error {
	defer res.Body.Close()
	return xml.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(into)
}

func (b *bucket) abandon(ctx context.Context, name, upload string) error {
	return b.quiet(ctx, call{method: "DELETE", name: name, query: map[string]string{"uploadId": upload}}, errNoUpload)
}
