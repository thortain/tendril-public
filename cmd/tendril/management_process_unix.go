//go:build !windows

package main

import "os/exec"

func hideManagementProcess(*exec.Cmd) {}
