package web

import (
	"context"
	"crypto/rand"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"math"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/marixdev/benix/internal/report"
	_ "modernc.org/sqlite"
)

//go:embed page.html
var pageHTML string

var page = template.Must(template.New("page").Funcs(template.FuncMap{
	"groups":  groupMetrics,
	"measure": formatMetric,
	"memory":  formatMemory,
}).Parse(pageHTML))

type pageData struct {
	Origin   string
	Items    []entry
	Entry    *entry
	Partners []partner
}

type metricGroup struct {
	Key     string
	Title   string
	Metrics []report.Metric
}

func groupMetrics(metrics []report.Metric) []metricGroup {
	groups := []metricGroup{
		{Key: "cpu", Title: "Processor"},
		{Key: "memory", Title: "Memory"},
		{Key: "disk", Title: "Storage"},
		{Key: "network", Title: "Network"},
	}
	for _, m := range metrics {
		for i := range groups {
			if groups[i].Key == m.Group {
				groups[i].Metrics = append(groups[i].Metrics, m)
				break
			}
		}
	}
	visible := groups[:0]
	for _, group := range groups {
		if len(group.Metrics) != 0 {
			visible = append(visible, group)
		}
	}
	return visible
}

func formatMetric(m report.Metric) string {
	if m.Group == "network" && m.Unit == "B/s" {
		return fmt.Sprintf("%.2f Mbps", m.Value*8/1_000_000)
	}
	return fmt.Sprintf("%.2f %s", m.Value, m.Unit)
}

func formatMemory(bytes uint64) string {
	if bytes == 0 {
		return "—"
	}
	if bytes < 1<<30 {
		return fmt.Sprintf("%.0f MiB", float64(bytes)/(1<<20))
	}
	return fmt.Sprintf("%.2f GiB", float64(bytes)/(1<<30))
}

var validID = regexp.MustCompile("^[a-f0-9]{32}$")

type Server struct {
	db     *sql.DB
	origin string
}

type entry struct {
	ID       string        `json:"id"`
	Unlisted bool          `json:"unlisted"`
	Report   report.Report `json:"report"`
}

func Open(path, origin string) (*Server, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Scheme != "http" && u.Scheme != "https") || (u.Path != "" && u.Path != "/") {
		return nil, errors.New("invalid public origin")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	dsn := (&url.URL{Scheme: "file", Path: absolute, RawQuery: "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err = db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS reports_v2 (
		id TEXT PRIMARY KEY,
		unlisted INTEGER NOT NULL,
		received INTEGER NOT NULL,
		report BLOB NOT NULL
	);
	CREATE INDEX IF NOT EXISTS reports_v2_recent ON reports_v2(unlisted, received DESC, id DESC);
	CREATE TABLE IF NOT EXISTS partners_v2 (id INTEGER PRIMARY KEY CHECK(id=1), data BLOB NOT NULL);
	INSERT OR IGNORE INTO partners_v2 (id,data) VALUES (1,'[]');`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Server{db: db, origin: strings.TrimRight(origin, "/")}, nil
}

func (s *Server) Close() error { return s.db.Close() }

func (s *Server) Handler(adminKey string) http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /{$}", s.home)
	m.HandleFunc("GET /r/{id}", s.details)
	m.HandleFunc("GET /sitemap.xml", s.sitemap)
	m.HandleFunc("GET /api/v2/partners", s.listPartners)
	m.HandleFunc("PUT /api/v2/partners", s.replacePartners(adminKey))
	m.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		if s.db.PingContext(r.Context()) != nil {
			http.Error(w, "database unavailable", 503)
			return
		}
		writeJSON(w, 200, map[string]string{"status": "ok"})
	})
	m.HandleFunc("POST /api/v2/reports", s.submit)
	m.HandleFunc("GET /api/v2/reports", s.apiList)
	m.HandleFunc("GET /api/v2/reports/{id}", s.apiDetails)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; frame-ancestors 'none'")
		w.Header().Set("Cache-Control", "no-store")
		m.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(value)
}

func (s *Server) submit(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	var input struct {
		Report   report.Report `json:"report"`
		Unlisted bool          `json:"unlisted"`
	}
	if err := dec.Decode(&input); err != nil || dec.Decode(new(any)) != io.EOF || !validReport(input.Report) {
		http.Error(w, "invalid Benix v2 report", 400)
		return
	}
	id := hex.EncodeToString(randBytes())
	data, err := json.Marshal(input.Report)
	if err != nil {
		http.Error(w, "invalid report", 400)
		return
	}
	// Bound retained reports and the upload payload for a small, single-server deployment.
	res, err := s.db.ExecContext(r.Context(), `INSERT INTO reports_v2 (id,unlisted,received,report)
		SELECT ?,?,?,? WHERE (SELECT COUNT(*) FROM reports_v2)<10000`,
		id, input.Unlisted, time.Now().UnixNano(), data)
	if err != nil {
		http.Error(w, "could not store report", 500)
		return
	}
	count, err := res.RowsAffected()
	if err != nil || count != 1 {
		http.Error(w, "report store is full", 503)
		return
	}
	w.Header().Set("Location", "/api/v2/reports/"+id)
	writeJSON(w, 201, map[string]string{"id": id, "url": s.origin + "/r/" + id})
}

func randBytes() []byte { b := make([]byte, 16); rand.Read(b); return b }

func validReport(r report.Report) bool {
	if r.Schema != report.Schema || r.At.IsZero() || len(r.Version) == 0 || len(r.Version) > 40 ||
		(r.Profile != "quick" && r.Profile != "full") || len(r.Metrics) == 0 || len(r.Metrics) > 96 ||
		len(r.System.OS) > 160 || len(r.System.Arch) > 32 || len(r.System.Kernel) > 160 || len(r.System.Virtualization) > 64 ||
		r.System.CPUs < 1 || r.System.Workers < 1 {
		return false
	}
	for _, m := range r.Metrics {
		if len(m.Name) == 0 || len(m.Name) > 120 || len(m.Unit) > 16 ||
			len(m.Method) > 256 || len(m.Error) > 256 || math.IsNaN(m.Value) || math.IsInf(m.Value, 0) || m.Value < 0 {
			return false
		}
		switch m.Group {
		case "cpu", "memory", "disk", "network":
		default:
			return false
		}
	}
	return true
}

func (s *Server) find(ctx context.Context, id string) (entry, error) {
	e := entry{ID: id}
	if !validID.MatchString(id) {
		return e, sql.ErrNoRows
	}
	var raw []byte
	err := s.db.QueryRowContext(ctx, "SELECT unlisted,report FROM reports_v2 WHERE id=?", id).Scan(&e.Unlisted, &raw)
	if err == nil {
		err = json.Unmarshal(raw, &e.Report)
	}
	return e, err
}

func (s *Server) recent(ctx context.Context) ([]entry, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id,report FROM reports_v2 WHERE unlisted=0 ORDER BY received DESC,id DESC LIMIT 20")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]entry, 0)
	for rows.Next() {
		var e entry
		var raw []byte
		if err := rows.Scan(&e.ID, &raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &e.Report); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Server) apiList(w http.ResponseWriter, r *http.Request) {
	items, err := s.recent(r.Context())
	if err != nil {
		http.Error(w, "could not load reports", 500)
		return
	}
	writeJSON(w, 200, items)
}

func (s *Server) apiDetails(w http.ResponseWriter, r *http.Request) {
	e, err := s.find(r.Context(), r.PathValue("id"))
	if err != nil {
		writeLookupError(w, err)
		return
	}
	writeJSON(w, 200, e)
}

func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	items, err := s.recent(r.Context())
	if err != nil {
		http.Error(w, "could not load reports", 500)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	partners, err := s.partners(r)
	if err != nil {
		http.Error(w, "could not load partners", 500)
		return
	}
	page.Execute(w, pageData{Origin: s.origin, Items: items, Partners: partners})
}

func (s *Server) details(w http.ResponseWriter, r *http.Request) {
	e, err := s.find(r.Context(), r.PathValue("id"))
	if err != nil {
		writeLookupError(w, err)
		return
	}
	if e.Unlisted {
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	page.Execute(w, pageData{Entry: &e})
}

func writeLookupError(w http.ResponseWriter, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "report not found", 404)
		return
	}
	http.Error(w, "could not load report", 500)
}
