package autoupdate

import (
	"context"
	"errors"
	"github.com/thortain/tendril-public/internal/protocol"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func (c Config) openBrokerRelease(parent context.Context, name string) (io.ReadCloser, error) {
	pin, err := os.ReadFile(filepath.Join(c.endpoint.StateDir, "broker-id"))
	if err != nil || strings.TrimSpace(string(pin)) == "" {
		return nil, errors.New("missing pinned broker identity")
	}
	conn, err := c.deviceConnection()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Minute)
	closeStream := func() { cancel(); conn.Close() }
	stream, err := protocol.Connect(ctx, conn)
	if err != nil {
		closeStream()
		return nil, err
	}
	d := protocol.Device{ID: c.endpoint.DeviceID, Route: c.endpoint.Route, Profile: c.endpoint.Profile}
	if err = protocol.Send(stream, protocol.Message{Kind: "installation-feed", Device: &d, ReleaseFile: name}); err != nil {
		closeStream()
		return nil, err
	}
	welcome, err := protocol.Recv(stream)
	if err != nil || welcome.Kind != "installation-feed-welcome" || welcome.BrokerID != strings.TrimSpace(string(pin)) {
		closeStream()
		return nil, errors.New("release feed or pinned broker identity unavailable")
	}
	r, w := io.Pipe()
	go func() {
		defer closeStream()
		for {
			frame, err := protocol.Recv(stream)
			if err == io.EOF {
				_ = w.Close()
				return
			}
			if err != nil {
				_ = w.CloseWithError(err)
				return
			}
			if frame.Kind != "installation-bytes" || frame.Version != protocol.Version || len(frame.Data) == 0 || len(frame.Data) > 24<<10 {
				_ = w.CloseWithError(errors.New("invalid release frame"))
				return
			}
			if _, err = w.Write(frame.Data); err != nil {
				return
			}
		}
	}()
	return r, nil
}
