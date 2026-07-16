// Package server supervises the running PalServer process.
//
// It owns start/stop/status of a single dedicated-server process and keeps a
// bounded tail of the server's own stdout/stderr for display in the web panel.
package server

import (
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"sync"
	"time"
)

// Process supervises one PalServer instance.
type Process struct {
	binary string
	args   []string
	echo   io.Writer

	mu   sync.Mutex
	cmd  *exec.Cmd
	log  *ringBuffer
	done chan struct{}
}

// New returns a supervisor for the given launcher binary and extra args.
// When echo is non-nil, server output is mirrored to it (e.g. the console)
// in addition to the bounded log kept for the panel.
func New(binary string, args []string, echo io.Writer) *Process {
	return &Process{binary: binary, args: args, echo: echo, log: newRing(64 * 1024)}
}

// Running reports whether the server process is currently alive.
func (p *Process) Running() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.running()
}

func (p *Process) running() bool {
	return p.cmd != nil && p.cmd.Process != nil && p.isAlive()
}

// isAlive is best-effort: once the wait goroutine has fired, done is closed.
func (p *Process) isAlive() bool {
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}

// PID returns the OS process id, or 0 when not running.
func (p *Process) PID() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.running() {
		return 0
	}
	return p.cmd.Process.Pid
}

// Logs returns the current tail of the server's output.
func (p *Process) Logs() string { return p.log.String() }

// Start launches the server. It errors if the server is already running.
func (p *Process) Start() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.running() {
		return fmt.Errorf("server already running (pid %d)", p.cmd.Process.Pid)
	}
	cmd := exec.Command(p.binary, p.args...)
	cmd.Dir = filepath.Dir(p.binary)
	var out io.Writer = p.log
	if p.echo != nil {
		out = io.MultiWriter(p.log, p.echo)
	}
	cmd.Stdout = out
	cmd.Stderr = out
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start %s: %w", p.binary, err)
	}
	attachToJob(cmd.Process) // die with the panel — no zombie servers
	p.cmd = cmd
	p.done = make(chan struct{})
	done := p.done
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	return nil
}

// Stop asks the server to exit and waits briefly, escalating to a kill if it
// does not terminate. On non-Windows it sends SIGTERM first so the game can
// flush its save; Windows only supports Kill.
func (p *Process) Stop() error {
	p.mu.Lock()
	if !p.running() {
		p.mu.Unlock()
		return nil
	}
	proc := p.cmd.Process
	done := p.done
	p.mu.Unlock()

	if runtime.GOOS == "windows" {
		// PalServer.exe is only a launcher: the actual game server runs as its
		// child and inherits our output pipe. Kill the whole tree — killing
		// just the parent orphans the game (still bound to the UDP port) and
		// leaves Wait() blocked on the pipe the child keeps open.
		if err := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(proc.Pid)).Run(); err != nil {
			_ = proc.Kill() // fallback; may orphan the child
		}
	} else {
		_ = proc.Signal(syscall.SIGTERM)
	}
	select {
	case <-done:
		return nil
	case <-time.After(15 * time.Second):
		if runtime.GOOS == "windows" {
			return fmt.Errorf("server process tree did not exit")
		}
		return proc.Kill()
	}
}
