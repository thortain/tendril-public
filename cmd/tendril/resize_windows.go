//go:build windows

package main

import "os"

func winchSignal() os.Signal { return nil }
