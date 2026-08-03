//go:build !windows

package server

import (
	"os"
	"os/exec"
	"syscall"
)

// prepareCmd puts the server in its own process group so the whole tree can
// be signalled at once. PalServer.sh runs the game binary as a child without
// exec, so signalling only the script leaves the game orphaned — still
// holding the UDP port and still autosaving over any world edits.
func prepareCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// terminateTree asks the whole group to exit, giving the game a chance to
// flush its save.
func terminateTree(p *os.Process) error {
	if err := syscall.Kill(-p.Pid, syscall.SIGTERM); err != nil {
		return p.Signal(syscall.SIGTERM) // group gone: fall back to the leader
	}
	return nil
}

// killTree force-kills the whole group.
func killTree(p *os.Process) error {
	if err := syscall.Kill(-p.Pid, syscall.SIGKILL); err != nil {
		return p.Kill()
	}
	return nil
}
