package web

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"regexp"
	"strings"
)

type asset struct {
	body, gz []byte // gz is nil when compressing doesn't help
	mime     string
	etag     string
	csp      string // pages only
}

var inlineScript = regexp.MustCompile(`(?s)<script(?:\s[^>]*)?>(.*?)</script>`)

// loadAssets reads the exported web app into memory. Requests are then map
// lookups, so no request path ever reaches the file system.
func loadAssets(dir fs.FS) (map[string]*asset, error) {
	assets := map[string]*asset{}
	err := fs.WalkDir(dir, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := fs.ReadFile(dir, p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(body)
		a := &asset{body: body, mime: mime.TypeByExtension(path.Ext(p)), etag: `"` + hex.EncodeToString(sum[:12]) + `"`}
		if a.mime == "" {
			a.mime = "application/octet-stream"
		}
		if a.gz, err = compress(body); err != nil {
			return err
		}
		if path.Ext(p) == ".html" {
			a.mime = "text/html; charset=utf-8"
			a.csp = pageCSP(body)
			p = strings.TrimSuffix(p, ".html")
		}
		assets["/"+p] = a
		return nil
	})
	if err == nil && assets["/app"] == nil {
		err = fmt.Errorf("app.html is missing")
	}
	return assets, err
}

func compress(body []byte) ([]byte, error) {
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	if _, err := z.Write(body); err != nil {
		return nil, err
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	if b.Len() >= len(body)*9/10 {
		return nil, nil
	}
	return b.Bytes(), nil
}

// pageCSP allows exactly the inline scripts Next.js put in this page, by
// hash, so injected ones don't run.
func pageCSP(html []byte) string {
	src := "'self'"
	for _, m := range inlineScript.FindAllSubmatch(html, -1) {
		if len(m[1]) == 0 {
			continue
		}
		sum := sha256.Sum256(m[1])
		src += " 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	}
	return "default-src 'none'; script-src " + src +
		"; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self'" +
		"; manifest-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
}

func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	// The marketing pages belong to the public showcase site.
	if r.URL.Path == "/" || r.URL.Path == "/dashboard" {
		http.Redirect(w, r, "/app", http.StatusFound)
		return
	}
	a, status := s.assets[r.URL.Path], http.StatusOK
	if a == nil {
		if a, status = s.assets["/404"], http.StatusNotFound; a == nil {
			http.NotFound(w, r)
			return
		}
	}
	h := w.Header()
	h.Set("Content-Type", a.mime)
	h.Set("Vary", "Accept-Encoding")
	if a.csp != "" {
		h.Set("Content-Security-Policy", a.csp)
	}
	if status == http.StatusOK {
		h.Set("ETag", a.etag)
		if strings.HasPrefix(r.URL.Path, "/_next/static/") {
			h.Set("Cache-Control", "public, max-age=31536000, immutable") // names contain a hash
		} else {
			h.Set("Cache-Control", "no-cache")
		}
		if r.Header.Get("If-None-Match") == a.etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	body := a.body
	if a.gz != nil && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		h.Set("Content-Encoding", "gzip")
		body = a.gz
	}
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		w.Write(body)
	}
}
