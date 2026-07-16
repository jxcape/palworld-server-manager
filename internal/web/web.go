// Package web serves the local control panel: a small REST API plus the
// embedded HTML/CSS/JS UI. Everything runs on the user's own machine and the
// UI is served from this binary, so there is no hosted app server to operate.
package web

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"sync"

	"palserver-manager/internal/config"
	"palserver-manager/internal/server"
	"palserver-manager/internal/steam"
)

//go:embed static
var staticFS embed.FS

// defaultServerArgs are the community-standard performance flags for the
// Palworld dedicated server.
var defaultServerArgs = []string{"-useperfthreads", "-NoAsyncLoadingThread", "-UseMultithreadForDS"}

// Server is the control-panel HTTP handler.
type Server struct {
	installDir string
	steam      *steam.Manager
	settings   *config.Settings

	mu   sync.Mutex
	proc *server.Process
	job  *job
}

type job struct {
	Name    string
	Running bool
	Err     string
	log     *safeBuf
}

// New wires a control panel over installDir. Existing on-disk settings are not
// re-parsed; the panel starts from Palworld defaults and lets the user re-save.
func New(installDir string) *Server {
	mgr := steam.New(installDir)
	mgr.MigrateLegacyInstall(os.Stdout)
	return &Server{
		installDir: installDir,
		steam:      mgr,
		settings:   config.Defaults(),
	}
}

// Handler returns the router for the whole panel.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/status", s.handleStatus)
	mux.HandleFunc("/api/settings", s.handleSettings)
	mux.HandleFunc("/api/install", s.handleInstall)
	mux.HandleFunc("/api/server/start", s.handleStart)
	mux.HandleFunc("/api/server/stop", s.handleStop)
	mux.HandleFunc("/api/logs", s.handleLogs)

	sub, _ := fs.Sub(staticFS, "static")
	mux.Handle("/", http.FileServer(http.FS(sub)))
	return mux
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	running, pid := false, 0
	if s.proc != nil {
		running, pid = s.proc.Running(), s.proc.PID()
	}
	var jobName, jobErr string
	busy := false
	if s.job != nil {
		jobName, jobErr, busy = s.job.Name, s.job.Err, s.job.Running
	}
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"installed":  s.steam.Installed(),
		"running":    running,
		"pid":        pid,
		"busy":       busy,
		"jobName":    jobName,
		"jobError":   jobErr,
		"port":       s.settings.Display("PublicPort"),
		"serverName": s.settings.Display("ServerName"),
		"lanIP":      lanIP(),
	})
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		fields := make([]map[string]any, 0, len(curatedFields))
		for _, f := range curatedFields {
			kind, _ := s.settings.Kind(f.Key)
			fields = append(fields, map[string]any{
				"key":     f.Key,
				"label":   f.Label,
				"help":    f.Help,
				"kind":    kindName(kind),
				"options": f.Options,
				"value":   s.settings.Display(f.Key),
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{"fields": fields})
	case http.MethodPost:
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if err := s.settings.Apply(body); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if err := s.settings.Write(s.steam.GameDir()); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleInstall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.mu.Lock()
	if s.job != nil && s.job.Running {
		s.mu.Unlock()
		writeErr(w, http.StatusConflict, errors.New("a task is already running"))
		return
	}
	j := &job{Name: "install", Running: true, log: &safeBuf{}}
	s.job = j
	s.mu.Unlock()

	go func() {
		err := s.steam.InstallOrUpdate(context.Background(), io.MultiWriter(j.log, os.Stdout))
		s.mu.Lock()
		j.Running = false
		if err != nil {
			j.Err = err.Error()
		}
		s.mu.Unlock()
	}()
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true})
}

func (s *Server) handleStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.steam.Installed() {
		writeErr(w, http.StatusBadRequest, errors.New("server not installed yet — run install first"))
		return
	}
	if s.proc == nil {
		s.proc = server.New(s.steam.PalServerBinary(), defaultServerArgs, os.Stdout)
	}
	if err := s.proc.Start(); err != nil {
		writeErr(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.mu.Lock()
	proc := s.proc
	s.mu.Unlock()
	if proc == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	if err := proc.Stop(); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	var installLog string
	if s.job != nil {
		installLog = s.job.log.String()
	}
	proc := s.proc
	s.mu.Unlock()
	var serverLog string
	if proc != nil {
		serverLog = proc.Logs()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"install": installLog,
		"server":  serverLog,
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]any{"error": err.Error()})
}

func kindName(k config.Kind) string {
	switch k {
	case config.KindString:
		return "string"
	case config.KindFloat:
		return "float"
	case config.KindInt:
		return "int"
	case config.KindBool:
		return "bool"
	case config.KindEnum:
		return "enum"
	default:
		return "string"
	}
}

// lanIP returns a best-effort private IPv4 for display, or "" if none.
func lanIP() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	for _, a := range addrs {
		ipnet, ok := a.(*net.IPNet)
		if !ok || ipnet.IP.IsLoopback() {
			continue
		}
		ip4 := ipnet.IP.To4()
		if ip4 != nil && ip4.IsPrivate() {
			return ip4.String()
		}
	}
	return ""
}

// safeBuf is a tiny concurrency-safe io.Writer used to capture task logs.
type safeBuf struct {
	mu  sync.Mutex
	buf []byte
}

func (b *safeBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	return len(p), nil
}

func (b *safeBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}
