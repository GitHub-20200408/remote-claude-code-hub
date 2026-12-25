//go:build !linux

package chat

import "os/exec"

func configureCommand(_ *exec.Cmd) error { return ErrUnsupported }
func terminateCommand(_ *exec.Cmd) error { return ErrUnsupported }
func killCommand(_ *exec.Cmd) error      { return ErrUnsupported }
