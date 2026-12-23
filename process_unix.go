//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

// prepareCLIOutput is a no-op where GUI executables keep console handles.
func prepareCLIOutput() {}

// detachProcess puts the auto-started Peapod app in its own session so it
// keeps running after the MCP stdio shim exits.
func detachProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
