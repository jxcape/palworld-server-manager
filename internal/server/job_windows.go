//go:build windows

package server

import (
	"os"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows does not kill child processes when their parent dies, so a closed
// panel (window X-ed, process killed) used to leave PalServer running as a
// zombie holding the UDP port — and, worse, still autosaving stale state over
// anything done to the world files in the meantime. A job object with
// KILL_ON_JOB_CLOSE ties the server's lifetime to the panel's: when the last
// handle (owned by this process) closes, the OS terminates the whole tree.
var (
	jobOnce sync.Once
	jobObj  windows.Handle
)

func attachToJob(p *os.Process) {
	jobOnce.Do(func() {
		h, err := windows.CreateJobObject(nil, nil)
		if err != nil {
			return
		}
		info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
			BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
				LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
			},
		}
		if _, err := windows.SetInformationJobObject(
			h, windows.JobObjectExtendedLimitInformation,
			uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)),
		); err != nil {
			windows.CloseHandle(h)
			return
		}
		jobObj = h
	})
	if jobObj == 0 || p == nil {
		return
	}
	h, err := windows.OpenProcess(
		windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(p.Pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)
	_ = windows.AssignProcessToJobObject(jobObj, h)
}
