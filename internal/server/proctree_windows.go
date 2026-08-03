//go:build windows

package server

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
)

// prepareCmd is a no-op on Windows: the job object created in Start covers
// the process tree.
func prepareCmd(cmd *exec.Cmd) {}

// terminateTree kills the launcher and its children. Windows has no graceful
// signal for console-less processes, so this is the same as killTree —
// PalServer.exe is only a launcher and killing just it would orphan the game
// binary that actually holds the port.
func terminateTree(p *os.Process) error { return killTree(p) }

func killTree(p *os.Process) error {
	if err := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(p.Pid)).Run(); err != nil {
		if err2 := p.Kill(); err2 != nil {
			return fmt.Errorf("taskkill: %v; kill: %w", err, err2)
		}
	}
	return nil
}
