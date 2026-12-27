// Copyright 2026 The Inktty Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package ttyd

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

// Page must stay ttyd 1.7.7's page byte for byte: THIRD-PARTY.txt
// describes these bytes.
func TestPageIsTtyds(t *testing.T) {
	sum := sha256.Sum256([]byte(Page))
	if got, want := hex.EncodeToString(sum[:]), "dea8c4fd372afc6984abe3857438421cc2ef3eb37a5ac5306a9080b5403a2140"; len(Page) != 729693 || got != want {
		t.Fatalf("Page: %d bytes, SHA-256 %s; want 729693 bytes, %s", len(Page), got, want)
	}
}

func TestMemPage(t *testing.T) {
	const body = "<!DOCTYPE html><html><head></head><body>page</body></html>"
	p, err := newMemPage(body)
	if err != nil {
		t.Fatal(err)
	}
	do := func(method string, hdr ...string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "/", nil)
		for i := 0; i < len(hdr); i += 2 {
			r.Header.Set(hdr[i], hdr[i+1])
		}
		w := httptest.NewRecorder()
		p.serve(w, r)
		return w
	}
	check := func(name string, w *httptest.ResponseRecorder, code int, etag, encoding string) {
		t.Helper()
		h := w.Header()
		if w.Code != code || h.Get("ETag") != etag || h.Get("Content-Encoding") != encoding ||
			h.Get("Vary") != "Accept-Encoding" || h.Get("Cache-Control") != "no-cache" ||
			h.Get("X-Frame-Options") != "SAMEORIGIN" {
			t.Errorf("%s: %d %v; want %d, ETag %s, Content-Encoding %q", name, w.Code, h, code, etag, encoding)
		}
	}

	w := do("GET")
	check("GET", w, 200, p.etag, "")
	if w.Body.String() != body || w.Header().Get("Content-Length") != strconv.Itoa(len(body)) ||
		w.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Errorf("GET: %q %v", w.Body.String(), w.Header())
	}

	w = do("GET", "Accept-Encoding", "deflate, gzip, br")
	check("GET gzip", w, 200, p.gzETag, "gzip")
	if w.Header().Get("Content-Length") != strconv.Itoa(w.Body.Len()) {
		t.Errorf("GET gzip: Content-Length %s, body %d bytes", w.Header().Get("Content-Length"), w.Body.Len())
	}
	zr, err := gzip.NewReader(w.Body)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := io.ReadAll(zr); err != nil || string(b) != body {
		t.Errorf("GET gzip: %q, %v", b, err)
	}

	check("gzip;q=0", do("GET", "Accept-Encoding", "gzip;q=0, identity"), 200, p.etag, "")

	w = do("HEAD", "Accept-Encoding", "gzip")
	check("HEAD gzip", w, 200, p.gzETag, "gzip")
	if w.Body.Len() != 0 || w.Header().Get("Content-Length") != strconv.Itoa(len(p.gz)) {
		t.Errorf("HEAD gzip: %d bytes, Content-Length %s", w.Body.Len(), w.Header().Get("Content-Length"))
	}

	for _, tt := range []struct {
		name, inm, ae string
		code          int
		etag          string
	}{
		{"same", p.etag, "", 304, p.etag},
		{"weak", "W/" + p.etag, "", 304, p.etag},
		{"list", `"x", ` + p.gzETag, "gzip", 304, p.gzETag},
		{"star", "*", "", 304, p.etag},
		{"other", `"x"`, "", 200, p.etag},
		{"gzip tag, plain request", p.gzETag, "", 200, p.etag},
		{"plain tag, gzip request", p.etag, "gzip", 200, p.gzETag},
	} {
		w := do("GET", "If-None-Match", tt.inm, "Accept-Encoding", tt.ae)
		enc := ""
		if tt.ae != "" && tt.code == 200 {
			enc = "gzip"
		}
		check("If-None-Match "+tt.name, w, tt.code, tt.etag, enc)
		if tt.code == 304 && (w.Body.Len() != 0 || w.Header().Get("Content-Type") != "") {
			t.Errorf("If-None-Match %s: body %d bytes, Content-Type %q", tt.name, w.Body.Len(), w.Header().Get("Content-Type"))
		}
	}
}

func TestAcceptsGzip(t *testing.T) {
	for _, tt := range []struct {
		ae   []string
		want bool
	}{
		{nil, false},
		{[]string{""}, false},
		{[]string{"gzip"}, true},
		{[]string{"GZIP"}, true},
		{[]string{"x-gzip"}, true},
		{[]string{"gzip, deflate, br, zstd"}, true},
		{[]string{"br", "gzip"}, true},
		{[]string{"gzip;q=0.5"}, true},
		{[]string{"gzip ; Q=0"}, false},
		{[]string{"gzip;q=0.000"}, false},
		{[]string{"gzip;q=bogus"}, false},
		{[]string{"identity", "deflate"}, false},
		{[]string{"gzipx"}, false},
		{[]string{"*"}, false},
	} {
		r := &http.Request{Header: http.Header{"Accept-Encoding": tt.ae}}
		if got := acceptsGzip(r); got != tt.want {
			t.Errorf("%q: %v, want %v", tt.ae, got, tt.want)
		}
	}
}

// The gzip copy of ttyd's page is about as small as ttyd's own.
func TestPageGzipSize(t *testing.T) {
	p, err := newMemPage(Page)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(p.gz); n > 200<<10 {
		t.Errorf("gzip: %d bytes; ttyd's is 191356", n)
	}
	if !bytes.Equal(p.body, []byte(Page)) {
		t.Error("body differs from Page")
	}
}
