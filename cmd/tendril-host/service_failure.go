package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// startup-failure sink (#153). A Windows service that only hands the service
// control manager an exit code erases the reason it stopped: the handler used
// to return `false, 1` for every failure, so a bind, file, database or
// configuration error was recorded by Windows as the generic "Incorrect
// function" and could not be reconstructed afterwards. The reason now goes to
// a small file next to the operator's config, which is a directory the service
// is already known to be able to read.
//
// The sink is deliberately narrow. It writes the timestamp and the error text
// only - never the config bytes, which hold enrollment material - and it is
// bounded, because a failure string is composed by whoever raised it and an
// unbounded write next to a config is how a log becomes an incident.
const failureSinkLimit = 4096
const failureLogLimit = 64 * 1024

// Bound the complete sink, not only an individual error. Keep one previous
// file for diagnosis across a recovery loop; neither file contains config data.
func appendStartupFailure(path string, when time.Time, e error) error {
	if e == nil {
		return nil
	}
	var line bytes.Buffer
	if err := writeStartupFailure(&line, when, e); err != nil {
		return err
	}
	if info, err := os.Stat(path); err == nil && info.Size()+int64(line.Len()) > failureLogLimit {
		if err := os.Remove(path + ".1"); err != nil && !os.IsNotExist(err) {
			return err
		}
		if err := os.Rename(path, path+".1"); err != nil {
			return err
		}
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(line.Bytes())
	if err == nil {
		err = f.Sync()
	}
	return err
}

// failureSinkPath is the diagnostic file beside the config it belongs to.
func failureSinkPath(configPath string) string {
	return filepath.Join(filepath.Dir(configPath), "tendril-host-startup-failure.log")
}

// writeStartupFailure records why the broker stopped. A nil error writes
// nothing: an ordinary stop is not a failure, and a sink that fills with
// clean-shutdown noise stops being evidence.
func writeStartupFailure(w io.Writer, when time.Time, e error) error {
	if e == nil {
		return nil
	}
	line := fmt.Sprintf("%s tendril-host stopped: %v\n", when.UTC().Format(time.RFC3339), e)
	if len(line) > failureSinkLimit {
		line = line[:failureSinkLimit]
	}
	_, err := io.WriteString(w, line)
	return err
}

// startupReadyTimeout bounds how long a service waits for its listeners before
// giving up. It is a bound on the wait, not a claim that readiness takes this
// long: a broker that cannot bind fails fast with a real error.
const startupReadyTimeout = 30 * time.Second

// waitReady decides what a service does before it claims it is Running (#153).
// Claiming Running before the listener exists is what made the reported
// incident undiagnosable: the API was absent while Windows believed the
// service was up.
//
// started=false with a nil error means the bound elapsed with no failure
// reported - a wedged initialization, which is its own kind of finding and is
// named as one by the caller rather than being turned into a silent retry.
func waitReady(ready <-chan struct{}, done <-chan error, timeout time.Duration) (started bool, e error) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-ready:
		return true, nil
	case e := <-done:
		return false, e
	case <-timer.C:
		return false, nil
	}
}

// readinessError names the timeout case, which has no error of its own.
func readinessError() error {
	return errors.New("startup readiness timeout: both broker listeners must become ready")
}
