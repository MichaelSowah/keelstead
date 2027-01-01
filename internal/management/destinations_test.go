// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"net/http/httptest"
	"strings"
	"testing"
)

const (
	formID   = "11111111-1111-4111-8111-111111111111"
	bucket   = `{"name":"Hetzner","type":"S3","keepDays":7,"endpoint":"s3.test","region":"eu","bucket":"b1","accessKey":"a","secretKey":"s"}`
	password = `"password":"fixture","form":`
)

func TestStorageRequests(t *testing.T) {
	base := "/api/v1/server/"
	for _, c := range []struct{ path, body, action string }{
		{"destinations/save", `{` + password + bucket + `}`, DestinationSave},
		{"destinations/save", `{"code":"123456",` + password + bucket + `}`, DestinationSave},
		{"destinations/save", `{"form":` + bucket + `}`, "invalid_post"},
		{"destinations/save", `{"code":"12345",` + password + bucket + `}`, "invalid_post"},
		{"destinations/save", `{` + password + strings.Replace(bucket, `"keepDays":7`, `"keepDays":8`, 1) + `}`, "invalid_post"},
		{"destinations/save", `{` + password + strings.Replace(bucket, `"Hetzner"`, `"Het\nzner"`, 1) + `}`, "invalid_post"},
		{"destinations/save", `{` + password + strings.Replace(bucket, `{`, `{"hostKey":"x",`, 1) + `}`, "invalid_post"},
		{"destinations/save", `{` + password + strings.Replace(bucket, `{`, `{"id":"offsite.json",`, 1) + `}`, "invalid_post"},
		{"destinations/host-key", `{"form":{"server":"nas.test","port":22}}`, DestinationKey},
		// The first request about an SFTP server never has a password in it.
		{"destinations/host-key", `{"form":{"server":"nas.test","port":22,"remotePassword":"x"}}`, "invalid_post"},
		{"destinations/host-key", `{` + password + `{"server":"nas.test","port":22}}`, "invalid_post"},
		{"destinations/test", `{"form":{"id":"` + formID + `"}}`, DestinationTest},
		{"destinations/test", `{"form":{"id":"offsite.json"}}`, DestinationTest},
		{"destinations/remove", `{` + password + `{"id":"` + formID + `"}}`, DestinationRemove},
		{"destinations/remove", `{` + password + `{"id":"offsite.json"}}`, "invalid_post"},
		{"destinations/remove", `{"form":{"id":"` + formID + `"}}`, "invalid_post"},
		{"disk-limits", `{"form":{"siteId":"` + formID + `","limitGB":0.01}}`, SetDiskLimit},
		{"disk-limits", `{"code":"123456","form":{"siteId":"` + formID + `","limitGB":null}}`, SetDiskLimit},
		{"disk-limits", `{"form":{"siteId":"` + formID + `"}}`, "invalid_post"},
		{"disk-limits", `{"form":{"siteId":"` + formID + `","limitGB":0}}`, "invalid_post"},
		{"disk-limits", `{"form":{"siteId":"` + formID + `","limitGB":-1}}`, "invalid_post"},
		{"settings", `{"form":{"display":"Web","region":"","timeZone":"UTC"}}`, SaveServerDetails},
		{"settings", `{"form":{"display":"Web","region":"","timeZone":"Local"}}`, "invalid_post"},
		{"settings", `{"form":{"display":"` + strings.Repeat("x", 65) + `","region":"","timeZone":"UTC"}}`, "invalid_post"},
	} {
		r := httptest.NewRequest("POST", base+c.path, strings.NewReader(c.body))
		r.Header.Set("Content-Type", "application/json")
		var got Request
		sessionHTTP(func(q *Request) Response { got = *q; return Response{Code: "storage_saved", ID: formID} }).ServeHTTP(httptest.NewRecorder(), r)
		if got.Action != c.action {
			t.Errorf("%s %s: %s, want %s", c.path, c.body, got.Action, c.action)
		}
		if strings.Contains(string(got.Body), "fixture") {
			t.Error("the password is in the form")
		}
	}
}

func TestStorageAnswers(t *testing.T) {
	for _, c := range []struct {
		res    Response
		status int
		body   string
	}{
		{Response{Code: "storage_saved"}, 204, ""},
		{Response{Code: DestinationTest, Trial: &DestinationTask{ID: formID, State: TaskRunning}}, 200, `"state":"running"`},
		{Response{Code: DestinationKey, Fingerprint: "SHA256:x"}, 200, `"fingerprint":"SHA256:x"`},
		{Response{Code: "copy_host_key"}, 409, `"code":"copy_host_key"`},
		{Response{Code: "destination_used"}, 409, `"code":"destination_used"`},
		{Response{Code: SiteLimit, Refusal: &CheckRefusal{Code: SiteLimit, Limit: 5, Found: 6}}, 409, `"limit":5`},
		{Response{Code: "invalid", Field: "Bucket"}, 400, `"field":"Bucket"`},
	} {
		r := httptest.NewRequest("POST", "/api/v1/server/destinations/test", strings.NewReader(`{"form":{"id":"`+formID+`"}}`))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		c.res.ID = formID
		sessionHTTP(func(*Request) Response { return c.res }).ServeHTTP(w, r)
		if w.Code != c.status || !strings.Contains(w.Body.String(), c.body) {
			t.Errorf("%s: %d %s", c.res.Code, w.Code, w.Body)
		}
	}
}
