//go:build !windows

package renderer

import "os/exec"

func configureHiddenCommand(_ *exec.Cmd) {}
