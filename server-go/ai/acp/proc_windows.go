//go:build windows

package acp

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"
)

func sysProcAttr() *syscall.SysProcAttr { return &syscall.SysProcAttr{HideWindow: true} }

// terminate ends the agent and everything it started. TerminateProcess alone
// ends only the cmd.exe an agent's .cmd runs in: an npx called off in the
// middle of a download went on downloading.
func terminate(p *os.Process) error {
	if gone(p.Signal(syscall.Signal(0))) {
		return os.ErrProcessDone // its number may be another process's by now
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, "taskkill", "/pid", strconv.Itoa(p.Pid), "/T", "/F")
	c.SysProcAttr = sysProcAttr()
	if c.Run() == nil {
		return nil
	}
	if err := p.Kill(); !gone(err) {
		return err
	}
	return os.ErrProcessDone
}

// gone: the process ended, or was waited for already (EINVAL).
func gone(err error) bool { return errors.Is(err, os.ErrProcessDone) || errors.Is(err, syscall.EINVAL) }

func isExecutable(fs.FileInfo) bool { return true }
