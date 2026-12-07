//go:build windows

package main

import (
	"context"
	"errors"
	"github.com/thortain/tendril-public/internal/autoupdate"
	"golang.org/x/sys/windows/svc"
	"log"
)

type updateService struct {
	run     func(context.Context) error
	prepare func() error
}

func (s *updateService) Execute(_ []string, requests <-chan svc.ChangeRequest, changes chan<- svc.Status) (bool, uint32) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	changes <- svc.Status{State: svc.StartPending}
	if s.prepare != nil {
		if err := s.prepare(); err != nil {
			log.Print(err)
			return true, 1
		}
	}
	done := make(chan error, 1)
	go func() { done <- s.run(ctx) }()
	state := svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	changes <- state
	for {
		select {
		case e := <-done:
			if e == nil {
				e = errors.New("supervisor returned unexpectedly")
			}
			if e != nil {
				log.Print(e)
				return true, 1
			}
			return false, 0
		case r := <-requests:
			switch r.Cmd {
			case svc.Interrogate:
				changes <- state
			case svc.Stop, svc.Shutdown:
				changes <- svc.Status{State: svc.StopPending}
				cancel()
				<-done
				// An explicit Stop/Shutdown must remain stopped, even if
				// cancellation interrupts a pending installation transaction.
				return false, 0
			}
		}
	}
}

// Disposable SCM drills may override the name at link time. Production builds
// retain the canonical names; command-line requests cannot choose a service.
var serviceName = ""

func configuredServiceName(c autoupdate.Config) (string, error) {
	name := "TendrilEndpoint"
	if c.Installation != nil {
		name = "TendrilInstallation"
	}
	if c.WindowsServiceName != "" {
		if c.WindowsServiceName != "TendrilAgentInstallation" || c.Installation == nil || c.Installation.ControllerInbox != "" {
			return "", errors.New("invalid Windows installation manager service name")
		}
		name = c.WindowsServiceName
	}
	return name, nil
}

func runService(c autoupdate.Config) error {
	name, err := configuredServiceName(c)
	if err != nil {
		return err
	}
	if serviceName != "" {
		name = serviceName
	}
	return svc.Run(name, &updateService{
		run:     func(ctx context.Context) error { return autoupdate.Run(ctx, c) },
		prepare: func() error { return configureRecovery(name) },
	})
}
