//go:build !windows

package soloist

import (
	"os"
	"os/exec"
)

func hide(*exec.Cmd) {}

func interrupt(p *os.Process) { p.Signal(os.Interrupt) }
