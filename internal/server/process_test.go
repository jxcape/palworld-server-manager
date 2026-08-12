package server

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// helperScript writes a tiny executable that stays alive until killed, or
// exits immediately when "die" is passed — standing in for the game server.
func helperScript(t *testing.T, die bool) string {
	t.Helper()
	dir := t.TempDir()
	if runtime.GOOS == "windows" {
		path := filepath.Join(dir, "fake.bat")
		body := "@echo off\r\nping -n 60 127.0.0.1 > nul\r\n"
		if die {
			body = "@echo off\r\nexit /b 1\r\n"
		}
		if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	path := filepath.Join(dir, "fake.sh")
	body := "#!/bin/sh\nsleep 60\n"
	if die {
		body = "#!/bin/sh\nexit 1\n"
	}
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestCrashedDistinguishesExitFromStop(t *testing.T) {
	// A process nobody asked to stop, which exits on its own, is a crash.
	p := New(helperScript(t, true), nil, io.Discard)
	if p.Crashed() {
		t.Error("a process that never started must not report a crash")
	}
	if err := p.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the fake server to exit", func() bool { return !p.Running() })
	if !p.Crashed() {
		t.Error("an unrequested exit should report as a crash")
	}

	// The same exit, after Stop was called, is not a crash.
	p2 := New(helperScript(t, false), nil, io.Discard)
	if err := p2.Start(); err != nil {
		t.Fatal(err)
	}
	if err := p2.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if p2.Running() {
		t.Fatal("Stop returned while the process was still running")
	}
	if p2.Crashed() {
		t.Error("a requested stop must not report as a crash")
	}
}

func TestCrashedClearsOnRestart(t *testing.T) {
	p := New(helperScript(t, true), nil, io.Discard)
	if err := p.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "first exit", func() bool { return p.Crashed() })

	// Restarting must clear the crash flag, or a watchdog would keep firing.
	p.binary = helperScript(t, false)
	if err := p.Start(); err != nil {
		t.Fatal(err)
	}
	if p.Crashed() {
		t.Error("Crashed stayed true after a successful restart")
	}
	if !p.Running() {
		t.Error("process should be running after restart")
	}
	_ = p.Stop()
}

func TestStartRefusesWhenAlreadyRunning(t *testing.T) {
	p := New(helperScript(t, false), nil, io.Discard)
	if err := p.Start(); err != nil {
		t.Fatal(err)
	}
	defer p.Stop()
	if err := p.Start(); err == nil {
		t.Error("expected an error when starting an already-running server")
	}
}

// TestStopKillsChildren guards the fix for launcher scripts: the game runs as
// a child of PalServer.sh/exe, so stopping must take the whole tree.
func TestStopKillsChildren(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell-script child topology is exercised on unix")
	}
	dir := t.TempDir()
	child := filepath.Join(dir, "child.sh")
	if err := os.WriteFile(child, []byte("#!/bin/sh\nsleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(dir, "parent.sh")
	// No exec: the script stays as the child's parent, exactly like PalServer.sh.
	if err := os.WriteFile(parent, []byte("#!/bin/sh\n"+child+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	p := New(parent, nil, io.Discard)
	if err := p.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the child to appear", func() bool {
		return exec.Command("pgrep", "-f", child).Run() == nil
	})
	if err := p.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	waitFor(t, "the child to be gone", func() bool {
		return exec.Command("pgrep", "-f", child).Run() != nil
	})
}
