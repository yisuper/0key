package uiassets

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed all:dist
var rawFS embed.FS

// DistFS returns the embedded frontend build filesystem rooted at dist/.
func DistFS() (fs.FS, error) {
	return fs.Sub(rawFS, "dist")
}

// FileServer returns an http.Handler serving the embedded SPA with fallback to index.html.
func FileServer() http.Handler {
	sub, err := DistFS()
	if err != nil {
		return http.NotFoundHandler()
	}
	fileSrv := http.FileServer(http.FS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if path == "" || path == "/" {
			fileSrv.ServeHTTP(w, r)
			return
		}
		trimmed := path[1:]
		if _, err := fs.Stat(sub, trimmed); err == nil {
			fileSrv.ServeHTTP(w, r)
			return
		}
		// SPA fallback to index.html
		r2 := r.Clone(r.Context())
		r2.URL.Path = "/"
		fileSrv.ServeHTTP(w, r2)
	})
}
