package server

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed all:web
var webFS embed.FS

func SPA() http.Handler {
	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		panic(err)
	}
	return spaHandler(sub)
}

// spaCSP keeps every frame on this origin, so a sandboxed attachment or app
// cannot navigate itself to another site and carry data out in the URL.
const spaCSP = "frame-src 'self'"

func spaHandler(fsys fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Security-Policy", spaCSP)
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if hasHiddenSegment(name) {
			http.NotFound(w, r)
			return
		}
		if name != "" {
			if info, err := fs.Stat(fsys, name); err == nil && !info.IsDir() {
				switch {
				case name == "index.html":
					w.Header().Set("Cache-Control", "no-cache")
				case strings.HasPrefix(name, "assets/"):
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				http.ServeFileFS(w, r, fsys, name)
				return
			}
		}
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/ws" {
			http.NotFound(w, r)
			return
		}
		if _, err := fs.Stat(fsys, "index.html"); err != nil {
			http.Error(w, "ui not built", http.StatusNotFound)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, fsys, "index.html")
	})
}

func hasHiddenSegment(name string) bool {
	for _, segment := range strings.Split(name, "/") {
		if strings.HasPrefix(segment, ".") {
			return true
		}
	}
	return false
}
