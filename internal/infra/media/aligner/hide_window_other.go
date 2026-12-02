//go:build !windows

package aligner

import "os/exec"

func configureCommand(_ *exec.Cmd) {}
