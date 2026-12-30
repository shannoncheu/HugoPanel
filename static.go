package main

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
)

func acceptsGzip(header string) bool {
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		segments := strings.Split(part, ";")
		if !strings.EqualFold(strings.TrimSpace(segments[0]), "gzip") {
			continue
		}
		q := 1.0
		for _, param := range segments[1:] {
			param = strings.TrimSpace(param)
			if k, v, ok := strings.Cut(param, "="); ok && strings.EqualFold(strings.TrimSpace(k), "q") {
				parsed, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
				if err != nil {
					q = 0
				} else {
					q = parsed
				}
			}
		}
		return q > 0
	}
	return false
}

func staticHandler(mux *http.ServeMux) {
	index, err := assets.ReadFile("web/index.html")
	if err != nil {
		log.Printf("missing embedded web/index.html: %v", err)
		return
	}
	serve := func(path, mime string, b []byte, immutable bool) {
		var buf bytes.Buffer
		z, _ := gzip.NewWriterLevel(&buf, 9)
		z.Write(b)
		z.Close()
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != path {
				http.NotFound(w, r)
				return
			}
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				w.Header().Set("Allow", "GET, HEAD")
				http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
				return
			}
			w.Header().Set("Content-Type", mime)
			w.Header().Set("Vary", "Accept-Encoding")
			if immutable {
				w.Header().Set("Cache-Control", "public,max-age=31536000,immutable")
			}
			body := b
			if acceptsGzip(r.Header.Get("Accept-Encoding")) {
				body = buf.Bytes()
				w.Header().Set("Content-Encoding", "gzip")
			}
			w.Header().Set("Content-Length", fmt.Sprint(len(body)))
			if r.Method == http.MethodHead {
				return
			}
			w.Write(body)
		})
	}
	appHash := ""
	for file, mime := range map[string]string{"app.js": "text/javascript; charset=utf-8", "style.css": "text/css; charset=utf-8"} {
		b, err := assets.ReadFile("web/" + file)
		if err != nil {
			log.Printf("missing embedded web/%s: %v", file, err)
			continue
		}
		h := digest(b)[:16]
		if file == "app.js" {
			appHash = h
		}
		path := "/" + h + "/" + file
		index = bytes.ReplaceAll(index, []byte("/"+file), []byte(path))
		serve(path, mime, b, true)
		serve("/"+file, mime, b, false)
	}
	if entries, err := assets.ReadDir("web"); err == nil {
		for _, entry := range entries {
			name := entry.Name()
			if !entry.Type().IsRegular() || !strings.HasPrefix(name, "chunk-") || !strings.HasSuffix(name, ".js") {
				continue
			}
			b, err := assets.ReadFile("web/" + name)
			if err != nil {
				log.Printf("missing embedded web/%s: %v", name, err)
				continue
			}
			serve("/"+name, "text/javascript; charset=utf-8", b, true)
			if appHash != "" {
				serve("/"+appHash+"/"+name, "text/javascript; charset=utf-8", b, true)
			}
		}
	}
	serve("/", "text/html; charset=utf-8", index, false)
}
