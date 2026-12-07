package main

import (
	"context"
	"errors"
	"github.com/thortain/tendril-public/internal/autoupdate"
	"golang.org/x/sys/windows/svc"
	"testing"
	"time"
)

func TestConfiguredServiceNameSeparatesControllerAndAgent(t *testing.T) {
	for _, tc := range []struct {
		name string
		cfg  autoupdate.Config
		want string
	}{
		{"endpoint", autoupdate.Config{}, "TendrilEndpoint"},
		{"legacy manager", autoupdate.Config{Installation: &autoupdate.InstallationConfig{}}, "TendrilInstallation"},
		{"controller manager", autoupdate.Config{Installation: &autoupdate.InstallationConfig{ControllerInbox: `C:\controller`}}, "TendrilInstallation"},
		{"colocated agent manager", autoupdate.Config{Installation: &autoupdate.InstallationConfig{}, WindowsServiceName: "TendrilAgentInstallation"}, "TendrilAgentInstallation"},
		{"arbitrary name", autoupdate.Config{Installation: &autoupdate.InstallationConfig{}, WindowsServiceName: "OtherService"}, ""},
		{"controller cannot select agent name", autoupdate.Config{Installation: &autoupdate.InstallationConfig{ControllerInbox: `C:\controller`}, WindowsServiceName: "TendrilAgentInstallation"}, ""},
		{"endpoint cannot select manager name", autoupdate.Config{WindowsServiceName: "TendrilAgentInstallation"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := configuredServiceName(tc.cfg)
			if tc.want == "" {
				if err == nil {
					t.Fatal("expected rejection")
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("got %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestRecoveryTargetAllowsOnlyTendrilServices(t *testing.T) {
	for _, name := range []string{"TendrilEndpoint", "TendrilInstallation", "TendrilAgentInstallation", "TendrilAgentInstallationTest-12345678"} {
		if !allowedRecoveryTarget(name) {
			t.Fatalf("valid target rejected: %s", name)
		}
	}
	for _, name := range []string{"OtherService", "TendrilAgentInstallationUnexpected", "TendrilInstallationTest-invalid", "TendrilAgentInstallationTest-123"} {
		if allowedRecoveryTarget(name) {
			t.Fatalf("invalid target accepted: %s", name)
		}
	}
}

func TestOperatorStopDoesNotInvokeFailureRecovery(t *testing.T) {
	for _, result := range []error{nil, context.Canceled, errors.New("transaction interrupted")} {
		requests := make(chan svc.ChangeRequest)
		statuses := make(chan svc.Status, 10)
		done := make(chan uint32, 1)
		s := updateService{run: func(ctx context.Context) error { <-ctx.Done(); return result }}
		go func() { _, code := s.Execute(nil, requests, statuses); done <- code }()
		<-statuses
		<-statuses
		requests <- svc.ChangeRequest{Cmd: svc.Stop}
		select {
		case code := <-done:
			if code != 0 {
				t.Fatal("operator stop requested recovery")
			}
		case <-time.After(time.Second):
			t.Fatal("stop hung")
		}
	}
}

func TestUnexpectedReturnTriggersServiceFailure(t *testing.T) {
	for _, result := range []error{nil, errors.New("failed")} {
		s := updateService{run: func(context.Context) error { return result }}
		_, code := s.Execute(nil, make(chan svc.ChangeRequest), make(chan svc.Status, 10))
		if code == 0 {
			t.Fatal("unexpected service exit reported success")
		}
	}
}

func TestRecoveryPreparationFailureDoesNotStartSupervisor(t *testing.T) {
	s := updateService{prepare: func() error { return errors.New("policy denied") }, run: func(context.Context) error { t.Fatal("started after denial"); return nil }}
	_, code := s.Execute(nil, make(chan svc.ChangeRequest), make(chan svc.Status, 10))
	if code == 0 {
		t.Fatal("policy failure hidden")
	}
}
