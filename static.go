package main

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"net/http"
	"strings"
)

func staticHandler(mux *http.ServeMux) {
	index, _ := assets.ReadFile("web/index.html")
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
			w.Header().Set("Content-Type", mime)
			w.Header().Set("Vary", "Accept-Encoding")
			if immutable {
				w.Header().Set("Cache-Control", "public,max-age=31536000,immutable")
			}
			body := b
			if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
				body = buf.Bytes()
				w.Header().Set("Content-Encoding", "gzip")
			}
			w.Header().Set("Content-Length", fmt.Sprint(len(body)))
			w.Write(body)
		})
	}
	for file, mime := range map[string]string{"app.js": "text/javascript; charset=utf-8", "style.css": "text/css; charset=utf-8"} {
		b, _ := assets.ReadFile("web/" + file)
		path := "/" + digest(b)[:16] + "/" + file
		index = bytes.ReplaceAll(index, []byte("/"+file), []byte(path))
		serve(path, mime, b, true)
		serve("/"+file, mime, b, false)
	}
	serve("/", "text/html; charset=utf-8", index, false)
}
