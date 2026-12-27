//go:build !windows

package main

import "syscall"

// private keeps the database and logs, which hold health data, readable by this user only.
func private() { syscall.Umask(0o077) }
