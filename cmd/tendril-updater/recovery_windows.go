package main

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc/mgr"
)

// Configure only the SCM service running this executable. Doing this as part
// of service startup means a signed Update also installs its recovery policy;
// there is no scheduled task or second deployment channel.
func allowedRecoveryTarget(name string) bool {
	return regexp.MustCompile(`^Tendril(?:Endpoint|Installation|AgentInstallation)(?:Test-[a-f0-9]{8,32})?$`).MatchString(name)
}

func configureRecovery(name string) error {
	if !allowedRecoveryTarget(name) {
		return errors.New("unexpected service recovery target")
	}
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(name)
	if err != nil {
		return err
	}
	defer s.Close()
	c, err := s.Config()
	if err != nil {
		return err
	}
	argv, err := windows.DecomposeCommandLine(c.BinaryPathName)
	exe, e := os.Executable()
	state, queryErr := s.Query()
	if err != nil || e != nil || queryErr != nil || state.ProcessId != uint32(os.Getpid()) || len(argv) != 4 || argv[1] != "-service" || argv[2] != "-config" || !strings.EqualFold(filepath.Clean(argv[0]), filepath.Clean(exe)) {
		return errors.New("recovery service identity does not match this process")
	}
	actions := []mgr.RecoveryAction{{Type: mgr.ServiceRestart, Delay: 5 * time.Second}, {Type: mgr.ServiceRestart, Delay: 15 * time.Second}, {Type: mgr.ServiceRestart, Delay: time.Minute}}
	if err = s.SetRecoveryActions(actions, 86400); err != nil {
		return err
	}
	if err = s.SetRecoveryActionsOnNonCrashFailures(true); err != nil {
		return err
	}
	actual, err := s.RecoveryActions()
	if err != nil {
		return err
	}
	flag, err := s.RecoveryActionsOnNonCrashFailures()
	if err != nil {
		return err
	}
	if !flag || len(actual) != len(actions) {
		return errors.New("service recovery readback mismatch")
	}
	for i, action := range actual {
		if action != actions[i] {
			return errors.New("service recovery actions differ from requested restart policy")
		}
	}
	return nil
}
