// Copyright 2026 The Inktty Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package ttyd

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
)

// Page is ttyd 1.7.7's own page, the one it serves without -I: index_html
// in its src/html.h at tag 1.7.7, uncompressed, unchanged. It bundles
// xterm.js, preact, ttyd's app and more; THIRD-PARTY.txt lists them and
// their licenses.
//
//go:embed index.html
var Page string

// memPage is a page served from memory, as is and gzip-compressed, each
// with its own ETag.
type memPage struct {
	body, gz     []byte
	etag, gzETag string
}

func newMemPage(page string) (*memPage, error) {
	var b bytes.Buffer
	zw, err := gzip.NewWriterLevel(&b, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := zw.Write([]byte(page)); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(page))
	tag := hex.EncodeToString(sum[:16])
	return &memPage{
		body:   []byte(page),
		gz:     b.Bytes(),
		etag:   `"` + tag + `"`,
		gzETag: `"` + tag + `-gzip"`,
	}, nil
}

// serve answers a GET or HEAD for the page. It ignores Range.
func (p *memPage) serve(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	setPageHeaders(h)
	h.Add("Vary", "Accept-Encoding")
	body, etag := p.body, p.etag
	if acceptsGzip(r) {
		body, etag = p.gz, p.gzETag
		h.Set("Content-Encoding", "gzip")
	}
	h.Set("ETag", etag)
	if noneMatch(r.Header.Get("If-None-Match"), etag) {
		h.Del("Content-Type")
		h.Del("Content-Encoding")
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	if r.Method == http.MethodGet {
		w.Write(body)
	}
}

// acceptsGzip reports whether r's Accept-Encoding names gzip (or x-gzip)
// without q=0. ttyd only looks for "gzip" in the header.
func acceptsGzip(r *http.Request) bool {
	for _, v := range r.Header.Values("Accept-Encoding") {
		for _, item := range strings.Split(v, ",") {
			coding, params, _ := strings.Cut(item, ";")
			coding = strings.ToLower(strings.TrimSpace(coding))
			if coding != "gzip" && coding != "x-gzip" {
				continue
			}
			ok := true
			for _, param := range strings.Split(params, ";") {
				k, v, _ := strings.Cut(strings.TrimSpace(param), "=")
				if strings.EqualFold(k, "q") {
					q, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
					ok = err == nil && q > 0
				}
			}
			if ok {
				return true
			}
		}
	}
	return false
}

// noneMatch reports whether an If-None-Match header value matches etag,
// with the weak comparison RFC 9110 prescribes for it.
func noneMatch(header, etag string) bool {
	for _, t := range strings.Split(header, ",") {
		t = strings.TrimSpace(t)
		if t == "*" || strings.TrimPrefix(t, "W/") == etag {
			return true
		}
	}
	return false
}
