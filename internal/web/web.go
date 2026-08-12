// Package web serves the local control panel: a small REST API plus the
// embedded HTML/CSS/JS UI. Everything runs on the user's own machine and the
// UI is served from this binary, so there is no hosted app server to operate.
package web

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"palserver-manager/internal/config"
	"palserver-manager/internal/sav"
	"palserver-manager/internal/server"
	"palserver-manager/internal/steam"
	"palserver-manager/internal/world"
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

	mu              sync.Mutex
	proc            *server.Process
	job             *job
	upd             updState
	bkp             bkpState
	wd              wdState
	authUser        string              // HTTP Basic credentials; empty means no auth
	authPass        string
	autoStart       bool                // start the game server when the panel starts
	importedPlayers map[string][]string // world id -> co-op player files at import time
	hostSteamID     map[string]string   // world id -> host SteamID64 from the import source path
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
	s := &Server{
		installDir: installDir,
		steam:      mgr,
		settings:   config.Defaults(),
	}
	s.wd.Enabled = true // sensible default for an always-on host
	s.loadPanelConfig()
	go s.autoUpdateLoop()
	go s.watchdogLoop()
	if s.autoStart {
		go s.startServerIfPossible()
	}
	return s
}

// startServerIfPossible launches the game server on panel startup for hosts
// running the panel as a service, so a reboot brings the world back by
// itself. Failures are reported through the panel rather than fatal: the
// user can always start it by hand.
func (s *Server) startServerIfPossible() {
	if !s.steam.Installed() {
		fmt.Fprintln(os.Stdout, "auto-start: server not installed yet, skipping")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.proc == nil {
		s.proc = server.New(s.steam.PalServerBinary(), defaultServerArgs, os.Stdout)
	}
	if err := s.proc.Start(); err != nil {
		fmt.Fprintf(os.Stdout, "auto-start failed: %v\n", err)
		return
	}
	fmt.Fprintln(os.Stdout, "auto-start: game server started")
}

// SetAuth requires HTTP Basic credentials for every panel request. Empty
// values leave the panel open, which is only safe on a loopback address.
func (s *Server) SetAuth(user, pass string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.authUser, s.authPass = user, pass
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
	mux.HandleFunc("/api/autostart", s.handleAutoStart)
	mux.HandleFunc("/api/autorestart", s.handleAutoRestart)
	mux.HandleFunc("/api/autobackup", s.handleAutoBackup)
	mux.HandleFunc("/api/autobackup/now", s.handleBackupNow)
	mux.HandleFunc("/api/autoupdate", s.handleAutoUpdate)
	mux.HandleFunc("/api/autoupdate/check", s.handleAutoUpdateCheck)
	mux.HandleFunc("/api/worlds", s.handleWorlds)
	mux.HandleFunc("/api/worlds/import", s.handleWorldImport)
	mux.HandleFunc("/api/worlds/fixhost", s.handleWorldFixHost)
	mux.HandleFunc("/api/worlds/fixbuildings", s.handleFixBuildings)

	sub, _ := fs.Sub(staticFS, "static")
	mux.Handle("/", http.FileServer(http.FS(sub)))

	s.mu.Lock()
	user, pass := s.authUser, s.authPass
	s.mu.Unlock()
	if user != "" && pass != "" {
		return basicAuth(mux, user, pass)
	}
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
	upd := s.upd
	bkp := s.bkp
	wd := s.wd
	autoStart := s.autoStart
	port := s.settings.Display("PublicPort")
	serverName := s.settings.Display("ServerName")
	s.mu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"installed":   s.steam.Installed(),
		"running":     running,
		"pid":         pid,
		"busy":        busy,
		"jobName":     jobName,
		"jobError":    jobErr,
		"port":        port,
		"serverName":  serverName,
		"lanIP":       lanIP(),
		"activeWorld": world.ActiveWorld(s.steam.GameDir()),
		"autoUpdate":  upd,
		"autoStart":   autoStart,
		"autoBackup":  bkp,
		"autoRestart": wd,
	})
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.mu.Lock()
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
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"fields": fields})
	case http.MethodPost:
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		s.mu.Lock()
		if err := s.settings.Apply(body); err != nil {
			s.mu.Unlock()
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		err := s.settings.Write(s.steam.GameDir())
		s.mu.Unlock()
		if err != nil {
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
	var installLog, worldLog string
	if s.job != nil {
		if s.job.Name == "world-import" || s.job.Name == "host-fix" || s.job.Name == "fix-buildings" {
			worldLog = s.job.log.String()
		} else {
			installLog = s.job.log.String()
		}
	}
	proc := s.proc
	s.mu.Unlock()
	var serverLog string
	if proc != nil {
		serverLog = proc.Logs()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"install": installLog,
		"world":   worldLog,
		"server":  serverLog,
	})
}

// handleAutoUpdate reads (GET) or toggles (POST {"enabled":bool}) the
// auto-update switch. The switch is persisted in panel.json.
func (s *Server) handleAutoUpdate(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.mu.Lock()
		upd := s.upd
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, upd)
	case http.MethodPost:
		var body struct {
			Enabled bool `json:"enabled"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		s.mu.Lock()
		s.upd.Enabled = body.Enabled
		s.mu.Unlock()
		s.savePanelConfig()
		if body.Enabled {
			s.autoUpdateTick(true)
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// handleAutoStart toggles whether the game server starts with the panel
// (POST {"enabled":bool}); the choice is persisted in panel.json.
func (s *Server) handleAutoStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.mu.Lock()
	s.autoStart = body.Enabled
	s.mu.Unlock()
	s.savePanelConfig()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleAutoRestart toggles bringing the game server back after a crash
// (POST {"enabled":bool}); persisted in panel.json.
func (s *Server) handleAutoRestart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.mu.Lock()
	s.wd.Enabled = body.Enabled
	if body.Enabled { // a fresh opt-in starts from a clean slate
		s.wd.Restarts, s.wd.LastResult = 0, ""
	}
	s.mu.Unlock()
	s.savePanelConfig()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleAutoBackup toggles the 30-minute world snapshot (POST
// {"enabled":bool}); the choice is persisted in panel.json.
func (s *Server) handleAutoBackup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s.mu.Lock()
	s.bkp.Enabled = body.Enabled
	s.mu.Unlock()
	s.savePanelConfig()
	if body.Enabled {
		go s.backupNow()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleBackupNow snapshots the world immediately ("지금 백업").
func (s *Server) handleBackupNow(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	go s.backupNow()
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true})
}

// backupNow runs one snapshot regardless of the interval or whether the
// world changed.
func (s *Server) backupNow() {
	worldID := world.ActiveWorld(s.steam.GameDir())
	if worldID == "" {
		s.mu.Lock()
		s.bkp.LastResult = "활성 월드가 없어 백업하지 않았습니다."
		s.mu.Unlock()
		return
	}
	s.mu.Lock()
	if s.bkp.running {
		s.mu.Unlock()
		return
	}
	s.bkp.running = true
	s.mu.Unlock()
	worldDir := filepath.Join(world.ServerWorldsDir(s.steam.GameDir()), worldID)
	s.runBackup(worldDir, world.WorldModTime(worldDir))
}

// handleAutoUpdateCheck forces a version check right now ("지금 확인").
func (s *Server) handleAutoUpdateCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.autoUpdateTick(true)
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true})
}

// handleWorlds lists worlds on the server and co-op saves found on this PC,
// plus whether the active world needs the co-op host character rebound.
func (s *Server) handleWorlds(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	gameDir := s.steam.GameDir()
	active := world.ActiveWorld(gameDir)
	s.mu.Lock()
	exclude := append([]string(nil), s.importedPlayers[active]...)
	steamID := s.hostSteamID[active]
	s.mu.Unlock()

	// When the host's Steam account is known, compute their server id
	// directly — the fix can then run without a throwaway character.
	var suggested map[string]any
	if steamID != "" {
		if g, err := sav.SteamIDToUID(steamID); err == nil {
			suggested = map[string]any{"steamID": steamID, "uid": g.Hex()}
		}
	}

	hf := world.HostFixCandidates(gameDir, exclude)
	if hf.NeedsFix && len(hf.Candidates) > 0 {
		// Show who each candidate id belongs to instead of a bare GUID.
		if players, err := sav.ListPlayers(filepath.Join(hf.WorldDir, "Level.sav")); err == nil {
			byUID := make(map[string]sav.PlayerInfo, len(players))
			for _, p := range players {
				byUID[p.UID] = p
			}
			for i := range hf.Candidates {
				if p, ok := byUID[hf.Candidates[i].ID]; ok {
					hf.Candidates[i].Name = p.Name
					hf.Candidates[i].Level = p.Level
				}
			}
		}
	}
	// When structures are stranded on the old id, offer the world's players
	// as repair targets: a world imported by an older build has no recorded
	// Steam account, and picking by character name beats typing a GUID.
	staleBuildings, worldDir := world.StaleBuildings(gameDir)
	var roster []sav.PlayerInfo
	if staleBuildings > 0 {
		if players, err := sav.ListPlayers(filepath.Join(worldDir, "Level.sav")); err == nil {
			for _, p := range players {
				if p.UID != sav.CoopHostID {
					roster = append(roster, p)
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"active":           active,
		"worlds":           world.Discover(gameDir),
		"hostFix":          hf,
		"hostFixSuggested": suggested,
		"staleBuildings":   staleBuildings,
		"buildingOwners":   roster,
	})
}

// handleFixBuildings repairs structure ownership in a world whose character
// was rebound before v0.4.6 (or by another tool): the base still belongs to
// the co-op host id, so storage boxes show an empty owner and will not open.
func (s *Server) handleFixBuildings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		NewGuid string `json:"newGuid"`
		SteamID string `json:"steamID"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	gameDir := s.steam.GameDir()
	active := world.ActiveWorld(gameDir)
	if body.NewGuid == "" {
		steamID := body.SteamID
		if steamID == "" {
			s.mu.Lock()
			steamID = s.hostSteamID[active]
			s.mu.Unlock()
		}
		g, err := sav.SteamIDToUID(steamID)
		if err != nil {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("이어받을 계정을 알 수 없습니다: %w", err))
			return
		}
		body.NewGuid = g.Hex()
	}
	count, worldDir := world.StaleBuildings(gameDir)
	if count == 0 {
		writeErr(w, http.StatusBadRequest, errors.New("옛 ID로 된 건물이 없습니다 — 복구할 것이 없습니다"))
		return
	}

	s.mu.Lock()
	if s.proc != nil && s.proc.Running() {
		s.mu.Unlock()
		writeErr(w, http.StatusConflict, errors.New("서버 실행 중에는 복구할 수 없습니다 — 먼저 정지해 주세요"))
		return
	}
	if s.job != nil && s.job.Running {
		s.mu.Unlock()
		writeErr(w, http.StatusConflict, errors.New("a task is already running"))
		return
	}
	j := &job{Name: "fix-buildings", Running: true, log: &safeBuf{}}
	s.job = j
	s.mu.Unlock()

	go func() {
		log := io.MultiWriter(j.log, os.Stdout)
		err := func() error {
			backup, err := world.BackupWorld(worldDir, filepath.Join(s.installDir, "backups"))
			if err != nil {
				return fmt.Errorf("백업 실패로 중단: %w", err)
			}
			fmt.Fprintf(log, "월드 백업 완료: %s\n", backup)
			_, err = sav.RebindBuildings(worldDir, sav.CoopHostID, body.NewGuid, log)
			return err
		}()
		s.mu.Lock()
		j.Running = false
		if err != nil {
			j.Err = err.Error()
		}
		s.mu.Unlock()
	}()
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true})
}

// handleWorldFixHost rebinds the co-op host character of the active world to
// the given player id (created by joining the server once). The world is
// backed up first; runs as a background job.
func (s *Server) handleWorldFixHost(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		NewGuid string `json:"newGuid"`
		SteamID string `json:"steamID"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || (body.NewGuid == "" && body.SteamID == "") {
		writeErr(w, http.StatusBadRequest, errors.New("이어받을 새 캐릭터 ID 또는 SteamID64가 필요합니다"))
		return
	}
	if body.NewGuid == "" {
		g, err := sav.SteamIDToUID(body.SteamID)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		body.NewGuid = g.Hex()
	}
	info := world.HostFixCandidates(s.steam.GameDir(), nil)
	if !info.NeedsFix {
		writeErr(w, http.StatusBadRequest, errors.New("활성 월드에 협동 호스트 캐릭터(0000...0001)가 없습니다"))
		return
	}

	s.mu.Lock()
	if s.proc != nil && s.proc.Running() {
		s.mu.Unlock()
		writeErr(w, http.StatusConflict, errors.New("서버 실행 중에는 캐릭터를 이어받을 수 없습니다 — 먼저 정지해 주세요"))
		return
	}
	if s.job != nil && s.job.Running {
		s.mu.Unlock()
		writeErr(w, http.StatusConflict, errors.New("a task is already running"))
		return
	}
	j := &job{Name: "host-fix", Running: true, log: &safeBuf{}}
	s.job = j
	s.mu.Unlock()

	go func() {
		log := io.MultiWriter(j.log, os.Stdout)
		err := func() error {
			backup, err := world.BackupWorld(info.WorldDir, filepath.Join(s.installDir, "backups"))
			if err != nil {
				return fmt.Errorf("백업 실패로 중단: %w", err)
			}
			fmt.Fprintf(log, "월드 백업 완료: %s\n", backup)
			return sav.FixHostSave(info.WorldDir, sav.CoopHostID, body.NewGuid, log)
		}()
		s.mu.Lock()
		j.Running = false
		if err != nil {
			j.Err = err.Error()
		}
		s.mu.Unlock()
	}()
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true})
}

// handleWorldImport makes the given world folder the server's active world
// (copying it into the server first when needed). Runs as a background job.
func (s *Server) handleWorldImport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Path            string `json:"path"`
		KeepWorldOption bool   `json:"keepWorldOption"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Path == "" {
		writeErr(w, http.StatusBadRequest, errors.New("월드 폴더 경로가 필요합니다"))
		return
	}

	s.mu.Lock()
	if s.proc != nil && s.proc.Running() {
		s.mu.Unlock()
		writeErr(w, http.StatusConflict, errors.New("서버 실행 중에는 월드를 바꿀 수 없습니다 — 먼저 정지해 주세요"))
		return
	}
	if s.job != nil && s.job.Running {
		s.mu.Unlock()
		writeErr(w, http.StatusConflict, errors.New("a task is already running"))
		return
	}
	j := &job{Name: "world-import", Running: true, log: &safeBuf{}}
	s.job = j
	s.mu.Unlock()

	go func() {
		id, err := world.Import(body.Path, s.steam.GameDir(), body.KeepWorldOption, io.MultiWriter(j.log, os.Stdout))
		if err == nil {
			// Remember which player files came with the world (co-op members,
			// never valid host-fix targets) and the host's Steam account from
			// the source path (lets the fix skip the throwaway-character step).
			ids := world.PlayerFileIDs(s.steam.GameDir(), id)
			steamID := world.SteamIDFromPath(body.Path)
			s.mu.Lock()
			if s.importedPlayers == nil {
				s.importedPlayers = map[string][]string{}
			}
			if s.hostSteamID == nil {
				s.hostSteamID = map[string]string{}
			}
			s.importedPlayers[id] = ids
			if steamID != "" {
				s.hostSteamID[id] = steamID
			}
			s.mu.Unlock()
			s.savePanelConfig()
		}
		s.mu.Lock()
		j.Running = false
		if err != nil {
			j.Err = err.Error()
		}
		s.mu.Unlock()
	}()
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true})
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
