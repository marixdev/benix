package web

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFrontendRetainsReportPrivacyAndPagination(t *testing.T) {
	dir := t.TempDir()
	app, err := Open(filepath.Join(dir, "reports.sqlite"), "https://preview.benix.test")
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<main>Benix V1 frontend</main>"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := app.SetFrontend(dir); err != nil {
		t.Fatal(err)
	}
	handler := app.Handler("")
	request := func(method, url, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(method, url, strings.NewReader(body)))
		return w
	}
	const payload = `{"report":{"schema":2,"version":"2.0.2","profile":"quick","created_at":"2026-12-12T00:00:00Z","system":{"os":"Linux","arch":"amd64","logical_cpus":2,"workers":2,"provider":"Example Systems"},"metrics":[],"network":[{"server":"Cloudflare","download_bps":12500000,"latency_ms":25}]},"unlisted":false}`
	public := request(http.MethodPost, "/api/v2/reports", payload)
	private := request(http.MethodPost, "/api/v2/reports", strings.Replace(payload, `"unlisted":false`, `"unlisted":true`, 1))
	if public.Code != 201 || private.Code != 201 {
		t.Fatalf("insert: %d %d", public.Code, private.Code)
	}
	id := strings.TrimPrefix(private.Header().Get("Location"), "/api/v2/reports/")
	for _, route := range []string{"/r/" + id, "/b/" + id} {
		page := request(http.MethodGet, route, "")
		if page.Code != 200 || page.Header().Get("X-Robots-Tag") == "" || !strings.Contains(page.Body.String(), "V1 frontend") {
			t.Fatalf("private route %s: %d %s", route, page.Code, page.Body)
		}
	}
	list := request(http.MethodGet, "/api/v2/reports?limit=1", "")
	if list.Code != 200 || list.Header().Get("X-Total-Count") != "1" || strings.Contains(list.Body.String(), id) {
		t.Fatalf("public pagination: %d %s", list.Code, list.Body)
	}
	providers := request(http.MethodGet, "/api/v2/providers", "")
	if providers.Code != 200 || !strings.Contains(providers.Body.String(), `"count":1,"name":"Example Systems"`) &&
		!strings.Contains(providers.Body.String(), `"name":"Example Systems","count":1`) {
		t.Fatalf("provider statistics: %d %s", providers.Code, providers.Body)
	}
}
