package web

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"strings"
)

// SetFrontend enables the separately built Benix website. The API and embedded
// pages remain available when no frontend directory is supplied.
func (s *Server) SetFrontend(dir string) error {
	if dir == "" {
		return nil
	}
	files := os.DirFS(dir)
	index, err := fs.Stat(files, "index.html")
	if err != nil {
		return err
	}
	if !index.Mode().IsRegular() {
		return errors.New("frontend index.html must be a regular file")
	}
	s.frontend = files
	return nil
}

func (s *Server) frontendIndex(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline' https://fonts.googleapis.com; font-src 'self' https://fonts.gstatic.com; img-src 'self' data: https:; base-uri 'none'; frame-ancestors 'none'")
	http.ServeFileFS(w, r, s.frontend, "index.html")
}

func (s *Server) frontendStatic(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/")
	info, err := fs.Stat(s.frontend, path)
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	if strings.HasPrefix(path, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	http.ServeFileFS(w, r, s.frontend, path)
}

func (s *Server) registerFrontend(m *http.ServeMux) {
	if s.frontend == nil {
		return
	}
	for _, path := range []string{"/benchmarks", "/providers", "/deals"} {
		m.HandleFunc("GET "+path, s.frontendIndex)
	}
	for _, path := range []string{"/assets/", "/os-logos/", "/downloads/", "/install", "/favicon.svg", "/placeholder.svg", "/og-image.svg", "/robots.txt"} {
		m.HandleFunc("GET "+path, s.frontendStatic)
	}
	m.HandleFunc("GET /b/{id}", s.details)
}
