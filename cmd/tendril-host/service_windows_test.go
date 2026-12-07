package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"golang.org/x/sys/windows/svc"
)

func TestServiceKeepsStartupPendingAndTreatsOperatorStopAsSuccess(t *testing.T) {
	ready := make(chan struct{})
	requests := make(chan svc.ChangeRequest)
	statuses := make(chan svc.Status, 10)
	failed := make(chan error, 1)
	h := handler{ready: ready, run: func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }, report: func(err error) { failed <- err }}
	done := make(chan uint32, 1)
	go func() { _, code := h.Execute(nil, requests, statuses); done <- code }()
	if status := <-statuses; status.State != svc.StartPending || status.WaitHint == 0 {
		t.Fatalf("startup: %+v", status)
	}
	requests <- svc.ChangeRequest{Cmd: svc.Interrogate}
	if status := <-statuses; status.State != svc.StartPending {
		t.Fatal("Running before readiness")
	}
	close(ready)
	if status := <-statuses; status.State != svc.Running {
		t.Fatalf("ready: %+v", status)
	}
	requests <- svc.ChangeRequest{Cmd: svc.Stop}
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("operator stop would trigger failure recovery: %d", code)
		}
	case <-time.After(time.Second):
		t.Fatal("stop hung")
	}
	select {
	case err := <-failed:
		t.Fatalf("normal stop logged as failure: %v", err)
	default:
	}
}

func TestServiceReportsStartupFailureWithoutRunning(t *testing.T) {
	want := errors.New("client API bind refused")
	var reported error
	h := handler{ready: make(chan struct{}), run: func(context.Context) error { return want }, report: func(err error) { reported = err }}
	statuses := make(chan svc.Status, 10)
	_, code := h.Execute(nil, make(chan svc.ChangeRequest), statuses)
	if code == 0 || reported != want {
		t.Fatalf("failure lost: exit=%d error=%v", code, reported)
	}
	close(statuses)
	for status := range statuses {
		if status.State == svc.Running {
			t.Fatal("failed start claimed Running")
		}
	}
}
