//go:build !windows

package server

import "os"

// attachToJob is Windows-only; on Unix a panel death leaves the server
// catchable via normal process management, and Stop() sends SIGTERM.
func attachToJob(p *os.Process) {}
