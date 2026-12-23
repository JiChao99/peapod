//go:build windows

package main

import (
	"os"
	"os/exec"
	"syscall"
)

// detachProcess starts the auto-launched Peapod app in its own process group,
// detached from the MCP client's console/session, so it stays open after the
// stdio shim exits.
func detachProcess(cmd *exec.Cmd) {
	const createNewProcessGroup = 0x00000200
	const detachedProcess = 0x00000008
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNewProcessGroup | detachedProcess}
}

// prepareCLIOutput lets CLI commands print to the parent console in the
// windowed (GUI-subsystem) Windows release build when stdout is not already
// redirected to a pipe, file, or console. Redirected handles are left alone.
func prepareCLIOutput() {
	h, err := syscall.GetStdHandle(syscall.STD_OUTPUT_HANDLE)
	if err == nil && h != 0 && h != syscall.InvalidHandle {
		if ft, ferr := syscall.GetFileType(h); ferr == nil && ft != syscall.FILE_TYPE_UNKNOWN {
			return
		}
	}
	attachConsole := syscall.NewLazyDLL("kernel32.dll").NewProc("AttachConsole")
	const attachParentProcess = ^uintptr(0) // (DWORD)-1
	if r, _, _ := attachConsole.Call(attachParentProcess); r == 0 {
		return
	}
	if f, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0); err == nil {
		os.Stdout = f
		os.Stderr = f
	}
}
