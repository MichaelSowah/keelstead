// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/moby/moby/client"
)

// Exercise the real Moby pull and inspect requests. The platform-filtered
// response can name the requested repo digest but identify its sibling.
func TestPullSameRepository(t *testing.T) {
	const repo = "docker.io/team/demo"
	first := "sha256:" + strings.Repeat("a", 64)
	second := "sha256:" + strings.Repeat("b", 64)
	configID := "sha256:" + strings.Repeat("c", 64)
	for _, tc := range []struct{ name, want string }{
		{"two images", second}, {"classic config ID", configID}, {"foreign ID", ""}, {"changed ID", ""}, {"invalid ID", ""},
		{"wrong platform", ""}, {"wrong OS", ""}, {"wrong repository", ""}, {"wrong digest", ""},
		{"wrong descriptor", ""}, {"missing metadata", ""}, {"inspect failed", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pulls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				q := r.URL.Query()
				if r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/images/create") {
					if pulls < 0 {
						t.Error("contacted the registry")
					}
					if q.Get("fromImage") != repo || q.Get("platform") != "linux/"+target.Architecture || (q.Get("tag") != first && q.Get("tag") != second) {
						t.Errorf("wrong pull %s", r.URL)
					}
					json.NewEncoder(w).Encode(map[string]string{"status": "complete"})
					return
				}
				if r.Method != "GET" {
					t.Errorf("unexpected request %s", r.URL)
					w.WriteHeader(400)
					return
				}
				if q.Has("platform") {
					t.Errorf("platform filter on inspection %s", r.URL)
				}
				id := second
				inspect := strings.TrimPrefix(r.URL.Path, "/v1.49/images/")
				inspect = strings.TrimSuffix(inspect, "/json")
				switch inspect {
				case repo + "@" + first, first:
					id = first
				case repo + "@" + second:
					if q.Has("platform") {
						id = first
					}
				case configID:
					id = configID
				default:
					t.Errorf("unexpected inspection %s", r.URL)
					w.WriteHeader(400)
					return
				}
				requested := second
				if inspect == first || inspect == repo+"@"+first {
					requested = first
				}
				out := map[string]any{"Id": id, "Config": map[string]any{}, "Os": "linux", "Architecture": target.Architecture, "RepoDigests": []string{"team/demo@" + requested}, "Descriptor": map[string]string{"digest": requested}}
				if requested == second {
					switch tc.name {
					case "classic config ID":
						out["Id"] = configID
						delete(out, "Descriptor")
					case "changed ID":
						out["Id"] = second
						if inspect != configID {
							out["Id"] = configID
						}
					case "invalid ID":
						out["Id"] = "invalid"
					case "foreign ID":
						out["Id"] = first
						delete(out, "Descriptor")
					case "wrong platform":
						out["Architecture"] = "unknown"
					case "wrong OS":
						out["Os"] = "windows"
					case "wrong repository":
						out["RepoDigests"] = []string{"other/demo@" + second}
					case "wrong digest":
						out["RepoDigests"] = []string{"team/demo@" + first}
					case "wrong descriptor":
						out["Descriptor"] = map[string]string{"digest": first}
					case "missing metadata":
						delete(out, "Config")
					case "inspect failed":
						http.Error(w, "inspect failed", 500)
						return
					}
				}
				json.NewEncoder(w).Encode(out)
			}))
			defer srv.Close()
			api, e := client.New(client.WithHost("tcp://"+srv.Listener.Addr().String()), client.WithAPIVersion("1.49"))
			if e != nil {
				t.Fatal(e)
			}
			d := &Docker{api: api}
			defer d.Close()
			if id, e := d.Pull(t.Context(), repo+"@"+first); e != nil || id != first {
				t.Fatal(id, e)
			}
			id, e := d.Pull(t.Context(), repo+"@"+second)
			if id != tc.want || (tc.want == "" && !errors.Is(e, ErrImagePull)) || (tc.want != "" && e != nil) {
				t.Fatalf("second image ID %q, err %v, want %q", id, e, tc.want)
			}
			// The same checks guard a copy that is already on the server,
			// and it must still be the recorded one.
			pulls = -1
			if tc.want == "" {
				if e := d.LocalImage(t.Context(), repo+"@"+second, second); e == nil {
					t.Fatal("accepted a mismatched copy")
				}
				return
			}
			if e := d.LocalImage(t.Context(), repo+"@"+second, tc.want); e != nil {
				t.Fatal(e)
			}
			for _, recorded := range []string{"", first} {
				if e := d.LocalImage(t.Context(), repo+"@"+second, recorded); e == nil {
					t.Fatal("accepted an unrecorded image", recorded)
				}
			}
		})
	}
}
