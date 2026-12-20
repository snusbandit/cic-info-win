package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"cic-info-win/internal/obd"
)

func extractMetaToken(t *testing.T, html string) string {
	t.Helper()
	re := regexp.MustCompile(`<meta name="cic-session-token" content="([0-9a-f]+)"`)
	m := re.FindStringSubmatch(html)
	if len(m) != 2 {
		t.Fatalf("session token meta tag not found in index.html")
	}
	return m[1]
}

func TestIndexInjectsTokenAndHealthOmitsToken(t *testing.T) {
	srv, err := NewServer("")
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()

	reqIdx := httptest.NewRequest(http.MethodGet, "/", nil)
	reqIdx.Host = "127.0.0.1:8080"
	recIdx := httptest.NewRecorder()
	h.ServeHTTP(recIdx, reqIdx)
	if recIdx.Code != http.StatusOK {
		t.Fatalf("index status %d", recIdx.Code)
	}
	if got := extractMetaToken(t, recIdx.Body.String()); got != srv.Token() {
		t.Fatalf("meta token mismatch")
	}

	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	req.Host = "127.0.0.1:8080"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("health status %d", rec.Code)
	}
	var health map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &health); err != nil {
		t.Fatal(err)
	}
	if _, leaked := health["token"]; leaked {
		t.Fatalf("/api/health must not leak session token")
	}

	reqPorts := httptest.NewRequest(http.MethodGet, "/api/ports", nil)
	reqPorts.Host = "127.0.0.1:8080"
	recPorts := httptest.NewRecorder()
	h.ServeHTTP(recPorts, reqPorts)
	if recPorts.Code != http.StatusOK {
		t.Fatalf("ports status %d", recPorts.Code)
	}
}

func TestRejectsSpoofedHostsAndCrossOrigin(t *testing.T) {
	srv, err := NewServer("")
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()

	for _, badHost := range []string{"localhost.evil.com:8080", "127.0.0.1.nip.io:8080", "evil.example"} {
		for _, path := range []string{"/", "/api/health", "/api/ports"} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Host = badHost
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("host %q path %q: expected 403, got %d", badHost, path, rec.Code)
			}
		}
	}

	reqOrigin := httptest.NewRequest(http.MethodPost, "/api/heartbeat", nil)
	reqOrigin.Host = "127.0.0.1:8080"
	reqOrigin.Header.Set("Origin", "https://evil.example")
	reqOrigin.Header.Set("X-Session-Token", srv.Token())
	recOrigin := httptest.NewRecorder()
	h.ServeHTTP(recOrigin, reqOrigin)
	if recOrigin.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin request, got %d", recOrigin.Code)
	}
}

func TestScanEndpointRequiresTokenIgnoresDbOverrideAndRunsSim(t *testing.T) {
	srv, err := NewServer("")
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()

	secretFile := filepath.Join(t.TempDir(), "secret.json")
	if err := os.WriteFile(secretFile, []byte(`not valid json`), 0o600); err != nil {
		t.Fatal(err)
	}

	// dbOverride injected in HTTP JSON body must be ignored (so scan succeeds using bundled DB)
	rawBody := `{"mode":"sim","simProfile":"f10-cic-late","ecuHex":"63","dbOverride":"` + strings.ReplaceAll(secretFile, `\`, `\\`) + `"}`

	reqUnauth := httptest.NewRequest(http.MethodPost, "/api/scan", strings.NewReader(rawBody))
	reqUnauth.Host = "127.0.0.1:8080"
	recUnauth := httptest.NewRecorder()
	h.ServeHTTP(recUnauth, reqUnauth)
	if recUnauth.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without token, got %d", recUnauth.Code)
	}

	reqOk := httptest.NewRequest(http.MethodPost, "/api/scan", bytes.NewBufferString(rawBody))
	reqOk.Host = "127.0.0.1:8080"
	reqOk.Header.Set("X-Session-Token", srv.Token())
	recOk := httptest.NewRecorder()
	h.ServeHTTP(recOk, reqOk)
	if recOk.Code != http.StatusOK {
		t.Fatalf("expected 200 (dbOverride ignored), got %d: %s", recOk.Code, recOk.Body.String())
	}

	var report obd.InspectionReport
	if err := json.Unmarshal(recOk.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Firmware.CarPlay.Status != "ready_c1a" {
		t.Fatalf("unexpected CarPlay status: %+v", report.Firmware.CarPlay)
	}
}

func TestHeartbeatAndShutdown(t *testing.T) {
	srv, err := NewServer("")
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()

	reqHB := httptest.NewRequest(http.MethodPost, "/api/heartbeat", nil)
	reqHB.Host = "127.0.0.1:8080"
	reqHB.Header.Set("X-Session-Token", srv.Token())
	recHB := httptest.NewRecorder()
	h.ServeHTTP(recHB, reqHB)
	if recHB.Code != http.StatusOK {
		t.Fatalf("expected 200 from heartbeat, got %d", recHB.Code)
	}

	reqSD := httptest.NewRequest(http.MethodPost, "/api/shutdown", nil)
	reqSD.Host = "127.0.0.1:8080"
	reqSD.Header.Set("X-Session-Token", srv.Token())
	recSD := httptest.NewRecorder()
	h.ServeHTTP(recSD, reqSD)
	if recSD.Code != http.StatusOK {
		t.Fatalf("expected 200 from shutdown, got %d", recSD.Code)
	}
}

func TestScanEndpointESeriesAutoFallback(t *testing.T) {
	srv, err := NewServer("")
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()

	body := `{"mode":"sim","protocol":"auto","simProfile":"e90-cic-c1a","ecuHex":"63"}`
	req := httptest.NewRequest(http.MethodPost, "/api/scan", strings.NewReader(body))
	req.Host = "127.0.0.1:8080"
	req.Header.Set("X-Session-Token", srv.Token())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var report obd.InspectionReport
	if err := json.Unmarshal(rec.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Protocol != "kwp2000" || report.Firmware.CarPlay.Status != "ready_c1a" || report.ESeries == nil || len(report.ESeries.Modules) != 3 {
		t.Fatalf("unexpected E-series API response: %+v", report)
	}
}
