package serverbrowser

import "syscall"

// Chromium dies with jarvisd (Pdeathsig), so a crash never leaves a member's browser running.
func sysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
}
