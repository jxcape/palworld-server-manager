package web

import (
	"fmt"
	"os"
	"time"
)

// The game server can die on its own — an engine fault leaves the world
// offline until a person notices, which on an always-on host can be days.
// The watchdog brings it back, with a cap so a server that cannot stay up
// (bad save, missing files, out of memory) is reported instead of being
// restarted forever.
const (
	watchdogInterval = 15 * time.Second
	// Long enough for the game to boot and crash again before we count it as
	// a fresh failure rather than a continuing one.
	crashWindow  = 10 * time.Minute
	maxRestarts  = 5
	restartDelay = 10 * time.Second
)

// wdState is the watchdog's UI-facing state. Guarded by Server.mu.
type wdState struct {
	Enabled    bool      `json:"enabled"`
	Restarts   int       `json:"restarts"`
	Last       time.Time `json:"last"`
	LastResult string    `json:"lastResult"`

	windowStart time.Time
}

func (s *Server) watchdogLoop() {
	for range time.Tick(watchdogInterval) {
		s.watchdogTick()
	}
}

// watchdogTick restarts the game server when it died without being asked to.
func (s *Server) watchdogTick() {
	s.mu.Lock()
	enabled := s.wd.Enabled
	proc := s.proc
	jobRunning := s.job != nil && s.job.Running
	s.mu.Unlock()

	if !enabled || proc == nil || jobRunning || !proc.Crashed() {
		return
	}
	// An update or import stops the server on purpose; those set stopWanted,
	// so reaching here means an actual crash.

	s.mu.Lock()
	now := time.Now()
	if s.wd.windowStart.IsZero() || now.Sub(s.wd.windowStart) > crashWindow {
		s.wd.windowStart = now
		s.wd.Restarts = 0
	}
	if s.wd.Restarts >= maxRestarts {
		if s.wd.LastResult == "" || !stringsHasPrefix(s.wd.LastResult, "재시작 중단") {
			s.wd.LastResult = fmt.Sprintf("재시작 중단 — %d분 안에 %d번 죽었습니다. 로그를 확인해 주세요.",
				int(crashWindow.Minutes()), maxRestarts)
			fmt.Fprintln(os.Stdout, "watchdog: "+s.wd.LastResult)
		}
		s.mu.Unlock()
		return
	}
	s.wd.Restarts++
	attempt := s.wd.Restarts
	s.mu.Unlock()

	fmt.Fprintf(os.Stdout, "watchdog: 서버가 예기치 않게 종료됨 — %s 후 재시작 (%d/%d)\n",
		restartDelay, attempt, maxRestarts)
	time.Sleep(restartDelay) // let ports and files settle before retrying

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.proc == nil || !s.proc.Crashed() {
		return // recovered or restarted by hand in the meantime
	}
	err := s.proc.Start()
	s.wd.Last = time.Now()
	if err != nil {
		s.wd.LastResult = fmt.Sprintf("자동 재시작 실패(%d/%d): %v", attempt, maxRestarts, err)
	} else {
		s.wd.LastResult = fmt.Sprintf("서버가 죽어 자동 재시작했습니다 (%d/%d)", attempt, maxRestarts)
	}
	fmt.Fprintln(os.Stdout, "watchdog: "+s.wd.LastResult)
}

// stringsHasPrefix avoids importing strings for one call.
func stringsHasPrefix(s, prefix string) bool {
	return len(s) >= len(prefix) && s[:len(prefix)] == prefix
}
