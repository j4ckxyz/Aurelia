package soloist

import (
	"os"
	"os/exec"
	"syscall"
)

// hide keeps a console window from opening for Soloist.
func hide(cmd *exec.Cmd) {
	const createNoWindow = 0x08000000
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}

// interrupt ends it: Windows has no softer way for a program without a
// console.
func interrupt(p *os.Process) { p.Kill() }
