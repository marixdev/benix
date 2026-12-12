package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestReportsPersistAndRespectVisibility(t *testing.T) {
	db := filepath.Join(t.TempDir(), "benix-v2.sqlite")
	app, err := Open(db, "https://benix.example")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { app.Close() }()
	payload := `{"report":{"schema":2,"version":"2.0.0","profile":"quick","created_at":"2026-12-12T00:00:00Z","system":{"os":"<script>","arch":"arm64","logical_cpus":1,"workers":1},"metrics":[{"group":"cpu","name":"SHA-256","value":5,"unit":"B/s"}]},"unlisted":%t}`
	request := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		app.Handler("test-admin-key").ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		return w
	}
	create := func(unlisted bool) string {
		t.Helper()
		res := request("POST", "/api/v2/reports", fmt.Sprintf(payload, unlisted))
		if res.Code != 201 {
			t.Fatalf("create: %d %s", res.Code, res.Body)
		}
		return strings.TrimPrefix(res.Header().Get("Location"), "/api/v2/reports/")
	}
	public, private := create(false), create(true)
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	app, err = Open(db, "https://benix.example")
	if err != nil {
		t.Fatal(err)
	}
	list := request("GET", "/api/v2/reports", "")
	if list.Code != 200 || !strings.Contains(list.Body.String(), public) || strings.Contains(list.Body.String(), private) {
		t.Fatalf("unexpected public listing: %d %s", list.Code, list.Body)
	}
	view := request("GET", "/r/"+private, "")
	if view.Code != 200 || !strings.Contains(view.Body.String(), "&lt;script&gt;") || view.Header().Get("X-Robots-Tag") == "" {
		t.Fatalf("unexpected unlisted report: %d %s", view.Code, view.Body)
	}
	if home := request("GET", "/", ""); home.Code != http.StatusOK || !strings.Contains(home.Body.String(), public) || strings.Contains(home.Body.String(), private) {
		t.Fatal("homepage did not show the expected reports")
	}
	if bad := request("POST", "/api/v2/reports", strings.Replace(fmt.Sprintf(payload, false), `"schema":2`, `"schema":1`, 1)); bad.Code != 400 {
		t.Fatalf("expected schema v1 to be rejected, got %d", bad.Code)
	}
}
