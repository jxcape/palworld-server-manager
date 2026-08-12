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
	"sync"
	"time"
)

// Process supervises one PalServer instance.
type Process struct {
	binary string
	args   []string
	echo   io.Writer

	mu          sync.Mutex
	cmd         *exec.Cmd
	log         *ringBuffer
	done        chan struct{}
	stopWanted  bool // set by Stop, so an exit can be told from a crash
	everStarted bool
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

// Crashed reports that the server exited on its own — it was started, is no
// longer alive, and nobody asked it to stop. The game's engine can die on an
// unhandled fault, and on an always-on host that otherwise leaves the world
// offline until someone notices.
func (p *Process) Crashed() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.everStarted && !p.stopWanted && !p.running()
}

// Start launches the server. It errors if the server is already running.
func (p *Process) Start() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.running() {
		return fmt.Errorf("server already running (pid %d)", p.cmd.Process.Pid)
	}
	cmd := exec.Command(p.binary, p.args...)
	cmd.Dir = filepath.Dir(p.binary)
	prepareCmd(cmd)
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
	p.stopWanted = false
	p.everStarted = true
	p.done = make(chan struct{})
	done := p.done
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	return nil
}

// Stop asks the server to exit and waits, escalating to a force kill if it
// does not terminate. Both platforms act on the whole process tree: the
// launcher (PalServer.exe / PalServer.sh) is not the game — signalling only
// it orphans a running game server that still holds the UDP port and keeps
// autosaving.
func (p *Process) Stop() error {
	p.mu.Lock()
	p.stopWanted = true
	if !p.running() {
		p.mu.Unlock()
		return nil
	}
	proc := p.cmd.Process
	done := p.done
	p.mu.Unlock()

	if err := terminateTree(proc); err != nil {
		return err
	}
	select {
	case <-done:
		return nil
	case <-time.After(30 * time.Second): // large worlds take a while to flush
		if err := killTree(proc); err != nil {
			return err
		}
		select {
		case <-done:
			return nil
		case <-time.After(10 * time.Second):
			return fmt.Errorf("server process tree did not exit")
		}
	}
}
