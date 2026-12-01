//go:build !windows

package main

import "syscall"

// detachAttr puts the child in its own session so it survives the parent's
// exit and any SIGHUP aimed at the console terminal.
func detachAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: true}
}
