package ap

import (
	"embed"
	"mime"
	"net/http"
	"path"
	"strings"

	"github.com/C01-JNU/apiarypost/config"
)

//go:embed ui/index.html ui/app.js ui/style.css
var uiFS embed.FS

func (s *Store) handleUI(w http.ResponseWriter, r *http.Request) {
	data, err := uiFS.ReadFile("ui/index.html")
	if err != nil {
		http.Error(w, "ui unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

func (s *Store) handleUIAssets(w http.ResponseWriter, r *http.Request) {
	base := strings.TrimRight(config.Webroot, "/") + "/ap/ui/"
	p := strings.TrimPrefix(r.URL.Path, base)
	if p == "" || strings.Contains(p, "..") {
		http.NotFound(w, r)
		return
	}
	clean := path.Clean("/" + p)
	if clean != "/"+p {
		http.NotFound(w, r)
		return
	}
	data, err := uiFS.ReadFile(path.Join("ui", p))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	ct := mime.TypeByExtension(path.Ext(p))
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}
