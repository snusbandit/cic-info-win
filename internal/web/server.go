package web

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"cic-info-win/internal/obd"
)

//go:embed assets/*
var embeddedAssets embed.FS

type Server struct {
	token      string
	dbOverride string
	httpServer *http.Server
	shutdownCh chan struct{}
	once       sync.Once
	scanMu     sync.Mutex
}

func NewServer(dbOverride string) (*Server, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return nil, err
	}
	return &Server{
		token:      hex.EncodeToString(buf),
		dbOverride: dbOverride,
		shutdownCh: make(chan struct{}),
	}, nil
}

func (s *Server) Token() string {
	return s.token
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	sub, err := fs.Sub(embeddedAssets, "assets")
	if err != nil {
		panic(err)
	}
	fileServer := http.FileServer(http.FS(sub))

	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/ports", s.handlePorts)
	mux.HandleFunc("POST /api/scan", s.handleScan)
	mux.HandleFunc("POST /api/shutdown", s.handleShutdown)
	mux.Handle("GET /", fileServer)

	return mux
}

func (s *Server) ListenAndServe(addr string, openBrowser bool) error {
	if addr == "" {
		addr = "127.0.0.1:0"
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}

	url := "http://" + ln.Addr().String() + "/"
	s.httpServer = &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- s.httpServer.Serve(ln)
	}()

	if openBrowser {
		_ = LaunchBrowser(url)
	}

	select {
	case <-s.shutdownCh:
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = s.httpServer.Shutdown(ctx)
		return nil
	case err := <-errCh:
		if err == http.ErrServerClosed {
			return nil
		}
		return err
	}
}

func (s *Server) isAuthorizedLocal(r *http.Request) bool {
	host := strings.ToLower(r.Host)
	if host != "" && !strings.HasPrefix(host, "127.0.0.1") && !strings.HasPrefix(host, "localhost") && !strings.HasPrefix(host, "[::1]") {
		return false
	}
	return r.Header.Get("X-Session-Token") == s.token
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"os":      runtime.GOOS,
		"arch":    runtime.GOARCH,
		"version": "0.1.0",
		"token":   s.token,
	})
}

func (s *Server) handlePorts(w http.ResponseWriter, _ *http.Request) {
	ports, err := obd.ListCandidatePorts()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error": err.Error(),
			"ports": []obd.PortInfo{},
		})
		return
	}
	if ports == nil {
		ports = []obd.PortInfo{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ports": ports,
	})
}

func (s *Server) handleScan(w http.ResponseWriter, r *http.Request) {
	if !s.isAuthorizedLocal(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "invalid or missing session token",
		})
		return
	}

	var opts obd.ScanOptions
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&opts); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "invalid JSON request: " + err.Error(),
		})
		return
	}
	if opts.DbOverride == "" && s.dbOverride != "" {
		opts.DbOverride = s.dbOverride
	}

	s.scanMu.Lock()
	report, trace, err := obd.RunScan(opts)
	s.scanMu.Unlock()

	if err != nil {
		code := "SCAN_FAILED"
		hint := ""
		if cicErr, ok := err.(*obd.CicError); ok {
			code = cicErr.Code
			hint = cicErr.Hint
		}
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"error": err.Error(),
			"code":  code,
			"hint":  hint,
			"trace": trace,
		})
		return
	}

	writeJSON(w, http.StatusOK, report)
}

func (s *Server) handleShutdown(w http.ResponseWriter, r *http.Request) {
	if !s.isAuthorizedLocal(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "invalid or missing session token",
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	go func() {
		time.Sleep(150 * time.Millisecond)
		s.once.Do(func() {
			close(s.shutdownCh)
		})
	}()
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func LaunchBrowser(url string) error {
	switch runtime.GOOS {
	case "windows":
		return exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", url).Start()
	case "darwin":
		return exec.Command("open", url).Start()
	default:
		return exec.Command("xdg-open", url).Start()
	}
}
