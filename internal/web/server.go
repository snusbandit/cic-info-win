package web

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"cic-info-win/internal/obd"
)

//go:embed assets/*
var embeddedAssets embed.FS

const AppVersion = "0.1.1"

type Server struct {
	token        string
	dbOverride   string
	httpServer   *http.Server
	shutdownCh   chan struct{}
	once         sync.Once
	scanMu       sync.Mutex
	activeScan   atomic.Bool
	seenClient   atomic.Bool
	lastActivity atomic.Int64
}

func NewServer(dbOverride string) (*Server, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return nil, err
	}
	s := &Server{
		token:      hex.EncodeToString(buf),
		dbOverride: dbOverride,
		shutdownCh: make(chan struct{}),
	}
	s.lastActivity.Store(time.Now().UnixNano())
	return s, nil
}

func (s *Server) Token() string {
	return s.token
}

func (s *Server) touch() {
	s.seenClient.Store(true)
	s.lastActivity.Store(time.Now().UnixNano())
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	sub, err := fs.Sub(embeddedAssets, "assets")
	if err != nil {
		panic(err)
	}
	fileServer := http.FileServer(http.FS(sub))

	mux.HandleFunc("GET /{$}", s.handleIndex)
	mux.HandleFunc("GET /index.html", s.handleIndex)
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/ports", s.handlePorts)
	mux.HandleFunc("POST /api/heartbeat", s.handleHeartbeat)
	mux.HandleFunc("POST /api/scan", s.handleScan)
	mux.HandleFunc("POST /api/shutdown", s.handleShutdown)
	mux.Handle("GET /", fileServer)

	return s.requireLoopbackHost(mux)
}

func (s *Server) requireLoopbackHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLoopbackHost(r.Host) {
			writeJSON(w, http.StatusForbidden, map[string]any{
				"error": "forbidden host",
			})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isLoopbackHostname(h string) bool {
	lower := strings.ToLower(strings.TrimSpace(h))
	return lower == "127.0.0.1" || lower == "localhost" || lower == "::1"
}

func isLoopbackHost(hostHeader string) bool {
	if hostHeader == "" {
		return false
	}
	if h, _, err := net.SplitHostPort(hostHeader); err == nil {
		return isLoopbackHostname(h)
	}
	return isLoopbackHostname(strings.Trim(hostHeader, "[]"))
}

func (s *Server) ListenAndServe(addr string, openBrowser bool, idleTimeout time.Duration) error {
	if addr == "" {
		addr = "127.0.0.1:0"
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}

	targetURL := "http://" + ln.Addr().String() + "/"
	s.httpServer = &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- s.httpServer.Serve(ln)
	}()

	if openBrowser {
		_ = LaunchBrowser(targetURL)
	}

	if idleTimeout > 0 {
		go s.runIdleWatchdog(idleTimeout)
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

func (s *Server) runIdleWatchdog(idleTimeout time.Duration) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-s.shutdownCh:
			return
		case <-ticker.C:
			if !s.seenClient.Load() || s.activeScan.Load() {
				continue
			}
			last := time.Unix(0, s.lastActivity.Load())
			if time.Since(last) >= idleTimeout {
				s.once.Do(func() {
					close(s.shutdownCh)
				})
				return
			}
		}
	}
}

func (s *Server) isAuthorizedLocal(r *http.Request) bool {
	if !isLoopbackHost(r.Host) {
		return false
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || !isLoopbackHostname(u.Hostname()) {
			return false
		}
	}
	if sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))); sfs != "" && sfs != "same-origin" && sfs != "none" {
		return false
	}
	provided := r.Header.Get("X-Session-Token")
	if len(provided) != len(s.token) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(provided), []byte(s.token)) == 1
}

func (s *Server) handleIndex(w http.ResponseWriter, _ *http.Request) {
	raw, err := embeddedAssets.ReadFile("assets/index.html")
	if err != nil {
		http.Error(w, "missing index.html", http.StatusInternalServerError)
		return
	}
	s.touch()
	rendered := bytes.ReplaceAll(raw, []byte("__SESSION_TOKEN__"), []byte(s.token))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(rendered)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"os":      runtime.GOOS,
		"arch":    runtime.GOARCH,
		"version": AppVersion,
	})
}

func (s *Server) handleHeartbeat(w http.ResponseWriter, r *http.Request) {
	if !s.isAuthorizedLocal(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "invalid or missing session token",
		})
		return
	}
	s.touch()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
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
	// Never allow HTTP callers to override the local firmware DB path.
	opts.DbOverride = s.dbOverride

	s.touch()
	s.activeScan.Store(true)
	s.scanMu.Lock()
	report, trace, err := obd.RunScan(opts)
	s.scanMu.Unlock()
	s.activeScan.Store(false)
	s.touch()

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
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func LaunchBrowser(targetURL string) error {
	switch runtime.GOOS {
	case "windows":
		return exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", targetURL).Start()
	case "darwin":
		return exec.Command("open", targetURL).Start()
	default:
		return exec.Command("xdg-open", targetURL).Start()
	}
}
