package web

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"palserver-manager/internal/palapi"
	"palserver-manager/internal/world"
)

// Auto-update: periodically compare the installed build against Steam's
// public branch and, when a new build is out, patch the server — but only
// while nobody is playing. Player presence is read from the game's own REST
// API, so a *running* server can only be auto-updated when RESTAPIEnabled and
// AdminPassword are set; a stopped server updates right away.
const (
	fullCheckInterval = 30 * time.Minute // how often to ask Steam for the latest build
	retryInterval     = 5 * time.Minute  // how often to re-check players while an update is pending
	updateGraceSecs   = 10               // shutdown notice given to the (empty) server

	// Auto-backup rides the same 30-minute cycle as the update check.
	backupInterval = 30 * time.Minute
	// 24 hours of history; a snapshot is a couple of MB, and identical
	// snapshots are skipped, so an idle world costs nothing.
	backupsKept = 48
)

// backupRuntime holds fields of the auto-backup state that are not sent to
// the UI. Guarded by Server.mu.
type backupRuntime struct {
	running      bool
	lastWorldMod time.Time
}

// updState is the auto-updater's UI-facing state. Guarded by Server.mu.
type updState struct {
	Enabled        bool      `json:"enabled"`
	Pending        bool      `json:"pending"` // a newer build is known to exist
	Checking       bool      `json:"checking"`
	InstalledBuild string    `json:"installedBuild"`
	LatestBuild    string    `json:"latestBuild"`
	LastCheck      time.Time `json:"lastCheck"`
	LastResult     string    `json:"lastResult"`
}

type panelConfig struct {
	AutoUpdate bool `json:"autoUpdate"`
	// AutoStart starts the game server as soon as the panel starts, so an
	// always-on host comes back up after a reboot without anyone clicking.
	AutoStart bool `json:"autoStart"`
	// AutoBackup snapshots the active world every 30 minutes.
	AutoBackup bool `json:"autoBackup"`
	// AutoRestart brings the game server back when it dies on its own. A
	// pointer so an existing panel.json written before this option still
	// gets the sensible default (on) rather than JSON's zero value.
	AutoRestart *bool `json:"autoRestart,omitempty"`
	// ImportedPlayers records, per world id, the player files that came with
	// the world when it was imported — the co-op friends. The host-fix UI
	// must never offer those as rebind targets.
	ImportedPlayers map[string][]string `json:"importedPlayers,omitempty"`
	// HostSteamID records, per world id, the SteamID64 parsed from the co-op
	// save's folder path at import time (co-op saves live under the host's
	// own account folder). It lets the panel compute the host's server id
	// directly, skipping the join-once-with-a-throwaway-character step.
	HostSteamID map[string]string `json:"hostSteamID,omitempty"`
}

func (s *Server) panelConfigPath() string { return filepath.Join(s.installDir, "panel.json") }

func (s *Server) loadPanelConfig() {
	b, err := os.ReadFile(s.panelConfigPath())
	if err != nil {
		return
	}
	var cfg panelConfig
	if json.Unmarshal(b, &cfg) == nil {
		s.upd.Enabled = cfg.AutoUpdate
		s.autoStart = cfg.AutoStart
		s.bkp.Enabled = cfg.AutoBackup
		if cfg.AutoRestart != nil {
			s.wd.Enabled = *cfg.AutoRestart
		}
		s.importedPlayers = cfg.ImportedPlayers
		s.hostSteamID = cfg.HostSteamID
	}
	if s.importedPlayers == nil {
		s.importedPlayers = map[string][]string{}
	}
	if s.hostSteamID == nil {
		s.hostSteamID = map[string]string{}
	}
}

func (s *Server) savePanelConfig() {
	s.mu.Lock()
	autoRestart := s.wd.Enabled
	cfg := panelConfig{
		AutoUpdate:      s.upd.Enabled,
		AutoStart:       s.autoStart,
		AutoBackup:      s.bkp.Enabled,
		AutoRestart:     &autoRestart,
		ImportedPlayers: s.importedPlayers,
		HostSteamID:     s.hostSteamID,
	}
	s.mu.Unlock()
	b, _ := json.MarshalIndent(cfg, "", "  ")
	_ = os.WriteFile(s.panelConfigPath(), b, 0o644)
}

func (s *Server) autoUpdateLoop() {
	for range time.Tick(time.Minute) {
		s.autoBackupTick()
		s.autoUpdateTick(false)
	}
}

// bkpState is the auto-backup's state; the exported fields reach the UI.
type bkpState struct {
	Enabled    bool      `json:"enabled"`
	Last       time.Time `json:"last"`
	LastResult string    `json:"lastResult"`
	Count      int       `json:"count"`

	backupRuntime
}

// autoBackupTick snapshots the active world every backupInterval, skipping
// worlds that have not been written since the last snapshot so an idle
// server does not accumulate identical copies.
func (s *Server) autoBackupTick() {
	s.mu.Lock()
	enabled := s.bkp.Enabled
	last := s.bkp.Last
	running := s.bkp.running
	s.mu.Unlock()
	if !enabled || running || time.Since(last) < backupInterval {
		return
	}

	worldID := world.ActiveWorld(s.steam.GameDir())
	if worldID == "" {
		return
	}
	worldDir := filepath.Join(world.ServerWorldsDir(s.steam.GameDir()), worldID)
	modTime := world.WorldModTime(worldDir)
	if modTime.IsZero() {
		return
	}

	s.mu.Lock()
	unchanged := !s.bkp.lastWorldMod.IsZero() && modTime.Equal(s.bkp.lastWorldMod)
	if unchanged {
		s.bkp.Last = time.Now() // re-arm the timer; nothing to copy
		s.mu.Unlock()
		return
	}
	s.bkp.running = true
	s.mu.Unlock()

	go s.runBackup(worldDir, modTime)
}

func (s *Server) runBackup(worldDir string, modTime time.Time) {
	// Ask the server to flush first when the REST API is available, so the
	// snapshot reflects live play rather than the last autosave.
	s.mu.Lock()
	restReady := s.proc != nil && s.proc.Running() &&
		s.settings.Display("RESTAPIEnabled") == "True" && s.settings.Display("AdminPassword") != ""
	restPort := s.settings.Display("RESTAPIPort")
	adminPW := s.settings.Display("AdminPassword")
	s.mu.Unlock()
	saved := ""
	if restReady {
		if err := palapi.New(restPort, adminPW).Save(); err == nil {
			saved = " (저장 후)"
			modTime = world.WorldModTime(worldDir)
		}
	}

	root := filepath.Join(s.installDir, "backups")
	path, err := world.Backup(worldDir, root, "auto")
	pruned := 0
	if err == nil {
		pruned = world.PruneBackups(root, "auto", backupsKept)
	}

	s.mu.Lock()
	s.bkp.running = false
	s.bkp.Last = time.Now()
	if err != nil {
		s.bkp.LastResult = "백업 실패: " + err.Error()
	} else {
		s.bkp.lastWorldMod = modTime
		s.bkp.Count = world.CountBackups(root, "auto")
		s.bkp.LastResult = fmt.Sprintf("%s%s 보관 (보관본 %d개, 오래된 %d개 정리)",
			filepath.Base(path), saved, s.bkp.Count, pruned)
	}
	s.mu.Unlock()
}

// autoUpdateTick decides whether a check is due and kicks it off in the
// background. forced (the "지금 확인" button) always runs a full check, even
// with auto-update disabled — it then only reports, without updating.
func (s *Server) autoUpdateTick(forced bool) {
	s.mu.Lock()
	busy := s.upd.Checking || (s.job != nil && s.job.Running)
	due := forced
	if !due && s.upd.Enabled {
		if s.upd.Pending {
			due = time.Since(s.upd.LastCheck) >= retryInterval
		} else {
			due = time.Since(s.upd.LastCheck) >= fullCheckInterval
		}
	}
	// A pending re-check only polls players (cheap); everything else asks Steam.
	fetchLatest := forced || !s.upd.Pending
	if busy || !due {
		s.mu.Unlock()
		return
	}
	s.upd.Checking = true
	s.mu.Unlock()
	go s.runUpdateCheck(fetchLatest)
}

func (s *Server) runUpdateCheck(fetchLatest bool) {
	defer func() {
		s.mu.Lock()
		s.upd.Checking = false
		s.mu.Unlock()
	}()

	setResult := func(format string, args ...any) {
		s.mu.Lock()
		s.upd.LastCheck = time.Now()
		s.upd.LastResult = fmt.Sprintf(format, args...)
		s.mu.Unlock()
	}

	installed := s.steam.InstalledBuildID()
	if installed == "" {
		setResult("서버가 설치되어 있지 않아 확인하지 않았습니다.")
		return
	}
	latest := ""
	if fetchLatest {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		var err error
		latest, err = s.steam.LatestBuildID(ctx)
		cancel()
		if err != nil {
			setResult("최신 버전 확인 실패: %v", err)
			return
		}
	} else {
		s.mu.Lock()
		latest = s.upd.LatestBuild
		s.mu.Unlock()
	}

	s.mu.Lock()
	s.upd.InstalledBuild, s.upd.LatestBuild = installed, latest
	enabled := s.upd.Enabled
	s.upd.Pending = latest != "" && latest != installed
	pending := s.upd.Pending
	s.mu.Unlock()

	if !pending {
		setResult("최신 버전입니다 (빌드 %s).", installed)
		return
	}
	if !enabled {
		setResult("새 빌드 %s 발견 — 자동 업데이트가 꺼져 있어 설치하지 않았습니다.", latest)
		return
	}
	s.executeUpdate(latest, setResult)
}

// executeUpdate patches to the given build if the server is empty (or not
// running), restarting it afterwards when we stopped it ourselves.
func (s *Server) executeUpdate(latest string, setResult func(string, ...any)) {
	s.mu.Lock()
	running := s.proc != nil && s.proc.Running()
	restEnabled := s.settings.Display("RESTAPIEnabled") == "True"
	adminPW := s.settings.Display("AdminPassword")
	restPort := s.settings.Display("RESTAPIPort")
	s.mu.Unlock()

	restart := false
	if running {
		if !restEnabled || adminPW == "" {
			setResult("새 빌드 %s 대기 중 — 접속자 확인을 하려면 서버 설정에서 REST API와 관리자 비밀번호를 켜 주세요.", latest)
			return
		}
		client := palapi.New(restPort, adminPW)
		players, err := client.Players()
		if err != nil {
			setResult("새 빌드 %s 대기 중 — REST API 응답 없음(%v). 서버가 아직 켜지는 중일 수 있습니다.", latest, err)
			return
		}
		if len(players) > 0 {
			setResult("새 빌드 %s 대기 중 — 접속자 %d명. 서버가 비면 업데이트합니다.", latest, len(players))
			return
		}
		fmt.Fprintf(os.Stdout, "auto-update: no players online, updating to build %s\n", latest)
		_ = client.Save()
		_ = client.Shutdown(updateGraceSecs, "server update")
		if !s.waitStopped(90 * time.Second) {
			s.mu.Lock()
			proc := s.proc
			s.mu.Unlock()
			if proc != nil {
				_ = proc.Stop()
			}
			s.waitStopped(20 * time.Second)
		}
		restart = true
	}

	s.mu.Lock()
	if s.job != nil && s.job.Running {
		s.mu.Unlock()
		setResult("다른 작업이 실행 중이라 업데이트를 미뤘습니다.")
		return
	}
	j := &job{Name: "auto-update", Running: true, log: &safeBuf{}}
	s.job = j
	s.mu.Unlock()

	err := s.steam.InstallOrUpdate(context.Background(), io.MultiWriter(j.log, os.Stdout))
	s.mu.Lock()
	j.Running = false
	if err != nil {
		j.Err = err.Error()
	}
	s.mu.Unlock()
	if err != nil {
		setResult("업데이트 실패: %v", err)
		return
	}

	s.mu.Lock()
	s.upd.InstalledBuild = s.steam.InstalledBuildID()
	s.upd.Pending = false
	s.mu.Unlock()

	msg := fmt.Sprintf("빌드 %s(으)로 업데이트 완료.", latest)
	if restart {
		s.mu.Lock()
		proc := s.proc
		s.mu.Unlock()
		if proc != nil {
			if err := proc.Start(); err != nil {
				msg += " 서버 재시작 실패: " + err.Error()
			} else {
				msg += " 서버를 다시 시작했습니다."
			}
		}
	}
	setResult("%s", msg)
}

// waitStopped polls until the server process is gone, returning false on
// timeout.
func (s *Server) waitStopped(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		running := s.proc != nil && s.proc.Running()
		s.mu.Unlock()
		if !running {
			return true
		}
		time.Sleep(time.Second)
	}
	return false
}
