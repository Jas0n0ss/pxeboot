//go:build windows

package main

import "syscall"

const detachedProcess = 0x00000008

// detachAttr starts the child without a console attached, so closing the
// terminal that started the server does not kill it.
func detachAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{CreationFlags: detachedProcess}
}
