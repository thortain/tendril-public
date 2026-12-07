//go:build windows

package autoupdate

import (
	"context"
	"errors"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

func ownedEndpoint(pid, parent int, executable string) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 32768)
	size := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &size) != nil || !samePath(windows.UTF16ToString(buf[:size]), executable) {
		return false
	}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(snap)
	var p windows.ProcessEntry32
	p.Size = uint32(unsafe.Sizeof(p))
	for e := windows.Process32First(snap, &p); e == nil; e = windows.Process32Next(snap, &p) {
		if p.ProcessID == uint32(pid) {
			return p.ParentProcessID == uint32(parent)
		}
	}
	return false
}

func (s installedService) withService(f func(*mgr.Service) error) error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	name := "TendrilEndpoint"
	if s.name == "tendril-host" {
		name = "TendrilHost"
	}
	service, err := m.OpenService(name)
	if err != nil {
		return err
	}
	defer service.Close()
	config, err := service.Config()
	if err != nil {
		return err
	}
	args, err := windows.DecomposeCommandLine(config.BinaryPathName)
	if err != nil || len(args) != 4 || !samePath(args[0], s.binary) || args[1] != "-service" || args[2] != "-config" || !samePath(args[3], s.config) {
		return errors.New("configured Windows service action does not match the installed component")
	}
	return f(service)
}

func (s installedService) validate(ctx context.Context) (int, error) {
	var pid int
	err := s.withService(func(service *mgr.Service) error {
		status, err := service.Query()
		if err != nil {
			return err
		}
		switch status.State {
		case svc.Running:
			pid = int(status.ProcessId)
			if pid == 0 {
				return errors.New("running service has no PID")
			}
		case svc.Stopped:
		default:
			return errors.New("Windows service is transitioning")
		}
		return ctx.Err()
	})
	return pid, err
}

func (s installedService) setRunning(ctx context.Context, running bool) error {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	return s.withService(func(service *mgr.Service) error {
		want := svc.Stopped
		if running {
			want = svc.Running
		}
		st, err := service.Query()
		if err != nil || st.State == want {
			return err
		}
		if running {
			err = service.Start()
		} else {
			_, err = service.Control(svc.Stop)
		}
		if err != nil {
			return err
		}
		tick := time.NewTicker(250 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-tick.C:
				st, err = service.Query()
				if err != nil || st.State == want {
					return err
				}
			}
		}
	})
}
