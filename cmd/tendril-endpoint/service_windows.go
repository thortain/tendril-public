//go:build windows

package main

import (
	"context"
	"log"
	"os"

	"github.com/thortain/tendril-public/internal/endpoint"
	"golang.org/x/sys/windows/svc"
)

func shutdownSignals() []os.Signal { return []os.Signal{os.Interrupt} }

type endpointService struct{ config, health string }

func (s *endpointService) Execute(_ []string, requests <-chan svc.ChangeRequest, changes chan<- svc.Status) (bool, uint32) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	changes <- svc.Status{State: svc.StartPending}
	finished := make(chan error, 1)
	go func() { finished <- endpoint.RunWithHealth(ctx, s.config, s.health) }()
	status := svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	changes <- status
	for {
		select {
		case err := <-finished:
			if err != nil {
				log.Printf("endpoint service stopped: %v", err)
				return true, 1
			}
			return false, 0
		case request := <-requests:
			switch request.Cmd {
			case svc.Interrogate:
				changes <- status
			case svc.Stop, svc.Shutdown:
				changes <- svc.Status{State: svc.StopPending}
				cancel()
				if err := <-finished; err != nil {
					return true, 1
				}
				return false, 0
			}
		}
	}
}
func runService(config, health string) error {
	return svc.Run("TendrilEndpoint", &endpointService{config: config, health: health})
}
