package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"cic-info-win/internal/obd"
)

func TestHealthAndPortsEndpoints(t *testing.T) {
	srv, err := NewServer("")
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()

	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("health status %d", rec.Code)
	}

	var health map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &health); err != nil {
		t.Fatal(err)
	}
	if health["token"] != srv.Token() {
		t.Fatalf("token mismatch")
	}

	reqPorts := httptest.NewRequest(http.MethodGet, "/api/ports", nil)
	recPorts := httptest.NewRecorder()
	h.ServeHTTP(recPorts, reqPorts)
	if recPorts.Code != http.StatusOK {
		t.Fatalf("ports status %d", recPorts.Code)
	}
}

func TestScanEndpointRequiresTokenAndRunsSimulator(t *testing.T) {
	srv, err := NewServer("")
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()

	body, _ := json.Marshal(obd.ScanOptions{
		Mode:       "sim",
		SimProfile: obd.SimF10CicLate,
		EcuHex:     "63",
	})

	// Missing token -> 403
	reqUnauth := httptest.NewRequest(http.MethodPost, "/api/scan", bytes.NewReader(body))
	reqUnauth.Host = "127.0.0.1:8080"
	recUnauth := httptest.NewRecorder()
	h.ServeHTTP(recUnauth, reqUnauth)
	if recUnauth.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without token, got %d", recUnauth.Code)
	}

	// Valid token -> 200
	reqOk := httptest.NewRequest(http.MethodPost, "/api/scan", bytes.NewReader(body))
	reqOk.Host = "127.0.0.1:8080"
	reqOk.Header.Set("X-Session-Token", srv.Token())
	recOk := httptest.NewRecorder()
	h.ServeHTTP(recOk, reqOk)
	if recOk.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", recOk.Code, recOk.Body.String())
	}

	var report obd.InspectionReport
	if err := json.Unmarshal(recOk.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Firmware.CarPlay.Status != "ready_c1a" {
		t.Fatalf("unexpected CarPlay status: %+v", report.Firmware.CarPlay)
	}
}
