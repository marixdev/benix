package web

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"encoding/xml"
	"io"
	"net/http"
	"net/url"
	"strings"
)

type partner struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

func (s *Server) partners(r *http.Request) ([]partner, error) {
	var raw []byte
	if err := s.db.QueryRowContext(r.Context(), "SELECT data FROM partners_v2 WHERE id=1").Scan(&raw); err != nil {
		return nil, err
	}
	var items []partner
	err := json.Unmarshal(raw, &items)
	return items, err
}

func (s *Server) listPartners(w http.ResponseWriter, r *http.Request) {
	items, err := s.partners(r)
	if err != nil {
		http.Error(w, "could not load partners", 500)
		return
	}
	writeJSON(w, 200, items)
}

func (s *Server) replacePartners(key string) http.HandlerFunc {
	expected := sha256.Sum256([]byte(key))
	return func(w http.ResponseWriter, r *http.Request) {
		if key == "" {
			http.NotFound(w, r)
			return
		}
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		provided := sha256.Sum256([]byte(token))
		if !ok || subtle.ConstantTimeCompare(provided[:], expected[:]) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "authentication required", 401)
			return
		}
		defer r.Body.Close()
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
		decoder.DisallowUnknownFields()
		var items []partner
		if decoder.Decode(&items) != nil || items == nil || decoder.Decode(new(any)) != io.EOF || len(items) > 30 {
			http.Error(w, "invalid partner list", 400)
			return
		}
		for _, item := range items {
			link, err := url.Parse(item.URL)
			if strings.TrimSpace(item.Name) == "" || len(item.Name) > 100 || len(item.URL) > 512 || err != nil ||
				link.Scheme != "https" || link.Hostname() == "" || link.User != nil {
				http.Error(w, "invalid partner name or URL", 400)
				return
			}
		}
		data, err := json.Marshal(items)
		if err != nil {
			http.Error(w, "invalid partner list", 400)
			return
		}
		if _, err = s.db.ExecContext(r.Context(), "UPDATE partners_v2 SET data=? WHERE id=1", data); err != nil {
			http.Error(w, "could not store partners", 500)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) sitemap(w http.ResponseWriter, r *http.Request) {
	items, err := s.recent(r.Context())
	if err != nil {
		http.Error(w, "could not load reports", 500)
		return
	}
	type location struct {
		URL string `xml:"loc"`
	}
	data := struct {
		XMLName   xml.Name   `xml:"urlset"`
		Namespace string     `xml:"xmlns,attr"`
		Locations []location `xml:"url"`
	}{Namespace: "http://www.sitemaps.org/schemas/sitemap/0.9", Locations: []location{{s.origin + "/"}}}
	for _, e := range items {
		data.Locations = append(data.Locations, location{s.origin + "/r/" + e.ID})
	}
	w.Header().Set("Content-Type", "application/xml")
	io.WriteString(w, xml.Header)
	xml.NewEncoder(w).Encode(data)
}
