package protocol

import (
	"encoding/hex"
	"fmt"
	"time"
)

const (
	MaxChunkSize = 64 << 10
)

// Transfer is the durable state of one broker-mediated chunked transfer.
// Upload moves bytes from the client through the broker into a staged file
// on the endpoint; finalization then places the staged content at the target
// path with the same create/replace guarantees as files.write. The endpoint
// stages under its own state directory; the staged offset is the resume
// point after any connection, endpoint or broker restart.
type Transfer struct {
	ID             string    `json:"transfer_id"`
	Digest         string    `json:"digest"`
	RequestID      string    `json:"request_id"`
	DeviceID       string    `json:"device_id"`
	Route          string    `json:"route"`
	Profile        string    `json:"profile"`
	Direction      string    `json:"direction"` // upload
	Path           string    `json:"path"`
	WriteMode      string    `json:"write_mode"`
	ExpectedSHA256 string    `json:"expected_sha256,omitempty"`
	SourceSHA256   string    `json:"source_sha256,omitempty"`
	Size           int64     `json:"size"`
	Offset         int64     `json:"offset"`
	State          string    `json:"state"` // staged, succeeded, failed, aborted, expired
	Created        time.Time `json:"created"`
	Updated        time.Time `json:"updated"`
	Expires        time.Time `json:"expires"`
	Error          string    `json:"error,omitempty"`
}

func (t Transfer) Validate() error {
	if t.RequestID == "" || len(t.RequestID) > 128 || t.DeviceID == "" || t.Route == "" || t.Profile == "" {
		return fmt.Errorf("EXPLICIT_TARGET_REQUIRED")
	}
	if t.Direction != "upload" && t.Direction != "download" {
		return fmt.Errorf("UNSUPPORTED_GUARANTEE: transfer direction must be upload or download")
	}
	if t.Path == "" {
		return fmt.Errorf("PATH_REQUIRED")
	}
	if t.Direction == "download" {
		if t.WriteMode != "" {
			return fmt.Errorf("INVALID_TRANSFER: write_mode does not apply to downloads")
		}
		if t.ExpectedSHA256 != "" {
			return fmt.Errorf("INVALID_TRANSFER: expected_sha256 applies to uploads only")
		}
	} else if t.WriteMode != "create" && t.WriteMode != "replace" {
		return fmt.Errorf("UNSUPPORTED_GUARANTEE: transfer finalization supports explicit create or replace only")
	}
	if t.Size < 0 {
		return fmt.Errorf("TRANSFER_SIZE_RANGE: size must be nonnegative")
	}
	for _, f := range []struct {
		name, value string
	}{{"expected_sha256", t.ExpectedSHA256}, {"source_sha256", t.SourceSHA256}} {
		if f.value != "" {
			if len(f.value) != 64 {
				return fmt.Errorf("INVALID_TRANSFER: %s must be 64 lowercase hex digits", f.name)
			}
			if _, e := hex.DecodeString(f.value); e != nil {
				return fmt.Errorf("INVALID_TRANSFER: %s must be 64 lowercase hex digits", f.name)
			}
		}
	}
	return nil
}

func validHex64(v string) bool {
	if len(v) != 64 {
		return false
	}
	_, e := hex.DecodeString(v)
	return e == nil
}
