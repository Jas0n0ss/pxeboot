package main

import (
	"log/slog"
	"os"
	"os/exec"
)

// restartSelf launches a detached copy of this binary with the same arguments
// and environment, then lets the caller exit. The child sleeps briefly before
// binding (PXEBOOT_RESTART_DELAY_MS) so the parent can release its ports first.
func restartSelf(log *slog.Logger) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	wd, _ := os.Getwd()
	cmd := exec.Command(exe, os.Args[1:]...)
	cmd.Dir = wd
	cmd.Env = append(os.Environ(), "PXEBOOT_RESTART_DELAY_MS=2500")
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = detachAttr()
	if err := cmd.Start(); err != nil {
		return err
	}
	log.Info("replacement process started", "pid", cmd.Process.Pid, "exe", exe, "dir", wd)
	return nil
}
