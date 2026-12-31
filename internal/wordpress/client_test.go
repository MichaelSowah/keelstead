// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package wordpress

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/keelstead/keelstead/internal/testutil"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestClientReadsTheDirectory(t *testing.T) {
	w := testutil.NewWordPress()
	w.Core("7.2", map[string]string{"index.php": "a"})
	w.Core("7.1.5", map[string]string{"index.php": "b"})
	w.Language("7.2", "de_DE", "Deutsch", map[string]string{"de_DE.mo": "x"})
	w.Plugin("woocommerce", "11.4.2", map[string]string{"woocommerce.php": "shop"}, map[string]any{
		"name": "WooCommerce &#8211; <b>Shop</b>\n", "author": `<a href="https://example.com">Automattic</a>`, "requires": "7.1", "requires_plugins": []string{"akismet", "../x"}})
	w.Theme("storefront", "4.6.2", map[string]string{"style.css": "x"}, map[string]any{"author": map[string]any{"display_name": "Automattic"}, "requires_plugins": false})
	c := Client{Transport: w}
	offers, err := c.Offers(t.Context())
	if err != nil || !slices.Equal(offers, []Offer{{"7.2", "7.4"}, {"7.1.5", "7.4"}}) {
		t.Fatal(offers, err)
	}
	languages, err := c.Languages(t.Context(), "7.2")
	if err != nil || len(languages) != 1 || languages[0] != (Translation{"Deutsch", Package{Language, "de_DE", "7.2"}}) {
		t.Fatal(languages, err)
	}
	shop, err := c.Newest(t.Context(), Plugin, "woocommerce")
	if err != nil || shop.Package != (Package{Plugin, "woocommerce", "11.4.2"}) || shop.Title != "WooCommerce – Shop" || shop.Author != "Automattic" ||
		shop.Needs != "7.1" || shop.PHP != "7.4" || shop.Tested != "7.2" || !slices.Equal(shop.Plugins, []string{"akismet"}) {
		t.Fatalf("%+v %v", shop, err)
	}
	theme, err := c.Newest(t.Context(), Theme, "storefront")
	if err != nil || theme.Author != "Automattic" || theme.Needs != "" || theme.Plugins != nil {
		t.Fatalf("%+v %v", theme, err)
	}
	for _, p := range []Package{{Core, "", "7.2"}, shop.Package, theme.Package, languages[0].Package} {
		var b bytes.Buffer
		if n, err := c.Download(t.Context(), p, 1<<20, &b); err != nil || n != int64(b.Len()) || !strings.HasPrefix(b.String(), "PK") {
			t.Fatal(p, n, err)
		}
		sums, ok, err := c.Sums(t.Context(), p)
		if err != nil || ok != (p.Kind == Core || p.Kind == Plugin) || ok != (len(sums) > 0) {
			t.Fatal(p, sums, ok, err)
		}
	}
	for _, asked := range w.Asked() {
		if !strings.HasPrefix(asked, "https://api.wordpress.org/") && !strings.HasPrefix(asked, "https://downloads.wordpress.org/") {
			t.Error(asked)
		}
	}
}

func TestClientRefuses(t *testing.T) {
	w := testutil.NewWordPress()
	w.Core("7.2", map[string]string{"index.php": "a"})
	w.Plugin("shop", "1.0", map[string]string{"shop.php": "x"}, nil)
	w.Plugin("other", "1.0", nil, map[string]any{"slug": "shop"})
	w.Plugin("odd", "1.0", nil, map[string]any{"version": "1/../../2"})
	c := Client{Transport: w}
	for name, got := range map[string]error{
		"unknown":       second(c.Newest(t.Context(), Plugin, "nothing")),
		"another name":  second(c.Newest(t.Context(), Plugin, "other")),
		"odd version":   second(c.Newest(t.Context(), Plugin, "odd")),
		"path as name":  second(c.Newest(t.Context(), Plugin, "../core")),
		"core by name":  second(c.Newest(t.Context(), Core, "shop")),
		"odd release":   second(c.Languages(t.Context(), "7.2-beta1")),
		"beta core":     second(c.Download(t.Context(), Package{Core, "", "7.3-RC1"}, 1<<20, io.Discard)),
		"wrong version": second(c.Download(t.Context(), Package{Plugin, "shop", "1.0/../2"}, 1<<20, io.Discard)),
		"no such":       second(c.Download(t.Context(), Package{Plugin, "shop", "9.9"}, 1<<20, io.Discard)),
	} {
		if got != NotFound {
			t.Error(name, got)
		}
	}
	before := len(w.Asked())
	_, _ = c.Download(t.Context(), Package{Language, "../../x", "7.2"}, 9, io.Discard)
	if len(w.Asked()) != before {
		t.Error("asked for an unchecked name")
	}
	var b bytes.Buffer
	if _, err := c.Download(t.Context(), Package{Core, "", "7.2"}, 10, &b); err != TooLarge || b.Len() != 0 {
		t.Error(err, b.Len())
	}
	// The length can be missing or wrong.
	w.Broken["/release/wordpress-7.2.zip"] = func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(strings.Repeat("x", 50))), ContentLength: -1, Request: r}, nil
	}
	if _, err := c.Download(t.Context(), Package{Core, "", "7.2"}, 10, &b); err != TooLarge || b.Len() > 11 {
		t.Error(err, b.Len())
	}
	for name, answer := range map[string]func(*http.Request) (*http.Response, error){
		"redirect": func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://example.com/x"}}, Body: http.NoBody, Request: r}, nil
		},
		"server error": func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 503, Body: http.NoBody, Request: r}, nil
		},
		"no text": func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("<html>")), Request: r}, nil
		},
		"no network": func(*http.Request) (*http.Response, error) { return nil, errors.New("dial tcp 198.51.100.1: refused") },
	} {
		w.Broken["/core/version-check/1.7/"], w.Broken["/plugin-checksums/shop/1.0.json"] = answer, answer
		_, err := c.Offers(t.Context())
		_, ok, other := c.Sums(t.Context(), Package{Plugin, "shop", "1.0"})
		if !errors.Is(err, Unreachable) || !errors.Is(other, Unreachable) || ok || strings.Contains(err.Error(), "198.51") {
			t.Error(name, err, other)
		}
	}
	for _, asked := range w.Asked() {
		if strings.Contains(asked, "example.com") {
			t.Error("followed a redirect")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	w.Broken["/core/version-check/1.7/"] = func(r *http.Request) (*http.Response, error) { return nil, r.Context().Err() }
	if _, err := c.Offers(ctx); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}

func second[T any](_ T, err error) error { return err }
