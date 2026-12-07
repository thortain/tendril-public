package main

import (
	"context"
	"errors"
	"time"

	"golang.org/x/sys/windows/svc"
)

type handler struct {
	run    func(context.Context) error
	report func(error) // records why run returned before the exit code erases it

	ready <-chan struct{} // closed by the broker once its listener is being served
}

// reported hands the failure to the sink, tolerating a nil reporter so a test
// handler can omit it. The reporting itself must never change the exit code:
// losing the diagnostic is bad, blocking shutdown to write it is worse.
func (h handler) reported(e error) {
	if h.report != nil {
		h.report(e)
	}
}

func (h handler) Execute(_ []string, r <-chan svc.ChangeRequest, s chan<- svc.Status) (bool, uint32) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	status := svc.Status{State: svc.StartPending, CheckPoint: 1, WaitHint: 10000}
	s <- status
	go func() { done <- h.run(ctx) }()
	timer := time.NewTimer(startupReadyTimeout)
	defer timer.Stop()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	ready := h.ready
	stopping := false
	for {
		select {
		case <-ready:
			ready = nil
			if !stopping {
				timer.Stop()
				status = svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
				s <- status
			}
		case e := <-done:
			if stopping && (e == nil || errors.Is(e, context.Canceled)) {
				return false, 0
			}
			if e == nil && status.State == svc.StartPending {
				e = errors.New("broker exited before both listeners became ready")
			}
			if e != nil {
				h.reported(e)
				return false, 1
			}
			return false, 0
		case <-timer.C:
			if stopping {
				h.reported(errors.New("broker stop timeout"))
			} else {
				h.reported(readinessError())
			}
			cancel()
			return false, 1
		case <-tick.C:
			if status.State == svc.StartPending || status.State == svc.StopPending {
				status.CheckPoint++
				s <- status
			}
		case c := <-r:
			switch c.Cmd {
			case svc.Interrogate:
				s <- status
			case svc.Stop, svc.Shutdown:
				if stopping {
					continue
				}
				stopping = true
				ready = nil
				status = svc.Status{State: svc.StopPending, CheckPoint: 1, WaitHint: 10000}
				s <- status
				cancel()
				timer.Reset(15 * time.Second)
			}
		}
	}
}

// A disposable native SCM drill overrides this at link time; installed builds
// retain the canonical service name and never touch the drill service.
var serviceName = "TendrilHost"

func runService(run func(context.Context) error, report func(error), ready <-chan struct{}) error {
	return svc.Run(serviceName, handler{run: run, report: report, ready: ready})
}
