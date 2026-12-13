package web

import (
	"context"
	"net/http"
	"strconv"
)

func pageParameters(r *http.Request) (limit, offset int, ok bool) {
	query := r.URL.Query()
	limit, offset = 20, 0
	if value := query.Get("limit"); value != "" {
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > 100 {
			return 0, 0, false
		}
		limit = n
	}
	if value := query.Get("offset"); value != "" {
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 || n > 10000 {
			return 0, 0, false
		}
		offset = n
	}
	return limit, offset, true
}

func (s *Server) publicCount(ctx context.Context) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM reports_v2 WHERE unlisted=0").Scan(&count)
	return count, err
}

type providerCount struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

func (s *Server) apiProviders(w http.ResponseWriter, r *http.Request) {
	limit, offset, ok := pageParameters(r)
	if !ok {
		http.Error(w, "invalid pagination", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	total, err := s.publicCount(ctx)
	if err != nil {
		http.Error(w, "could not load providers", 500)
		return
	}
	const publicProviders = `SELECT json_extract(CAST(report AS TEXT), '$.system.provider') AS name
		FROM reports_v2 WHERE unlisted=0 AND json_extract(CAST(report AS TEXT), '$.system.provider') <> ''`
	var totalProviders int
	err = s.db.QueryRowContext(ctx, "SELECT COUNT(DISTINCT name) FROM ("+publicProviders+")").Scan(&totalProviders)
	if err != nil {
		http.Error(w, "could not load providers", 500)
		return
	}
	rows, err := s.db.QueryContext(ctx, "SELECT name, COUNT(*) FROM ("+publicProviders+") GROUP BY name ORDER BY COUNT(*) DESC, name LIMIT ? OFFSET ?", limit, offset)
	if err != nil {
		http.Error(w, "could not load providers", 500)
		return
	}
	defer rows.Close()
	providers := make([]providerCount, 0)
	for rows.Next() {
		var provider providerCount
		if err := rows.Scan(&provider.Name, &provider.Count); err != nil {
			http.Error(w, "could not load providers", 500)
			return
		}
		providers = append(providers, provider)
	}
	if rows.Err() != nil {
		http.Error(w, "could not load providers", 500)
		return
	}
	writeJSON(w, 200, map[string]any{"providers": providers, "total": total, "totalProviders": totalProviders, "limit": limit, "offset": offset})
}
