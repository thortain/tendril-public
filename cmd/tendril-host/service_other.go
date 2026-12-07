//go:build !windows

package main

import (
	"context"
	"errors"
)

func runService(func(context.Context) error, func(error), <-chan struct{}) error {
	return errors.New("Windows service flag unsupported on this OS")
}
