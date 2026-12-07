package client

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

// TransferOptions drives one chunked transfer. LocalPath is a file on the
// host running this client (the agent host); RemotePath is the endpoint-side
// path. RequestID is the resume handle: pass the same value to resume after
// an interruption; when empty a fresh ID is generated and reported back in
// any error so the caller can recover.
type TransferOptions struct {
	RequestID      string
	DeviceID       string
	Route          string
	Profile        string
	LocalPath      string
	RemotePath     string
	Mode           string // create|replace (upload finalization)
	ExpectedSHA256 string // replace precondition (upload finalization)
}

func (o TransferOptions) validate(needMode bool) error {
	if o.DeviceID == "" || o.Route == "" || o.Profile == "" || o.LocalPath == "" || o.RemotePath == "" {
		return errors.New("transfer requires device, route, profile, local path and remote path")
	}
	if needMode {
		if o.Mode == "" {
			o.Mode = "create"
		}
		if o.Mode != "create" && o.Mode != "replace" {
			return errors.New("transfer mode must be create or replace")
		}
	}
	return nil
}

// TransferUpload streams LocalPath to RemotePath and returns the final
// transfer record. Interrupted uploads resume with the same RequestID.
func (c *Client) TransferUpload(ctx context.Context, o TransferOptions) (protocol.Transfer, error) {
	if e := o.validate(true); e != nil {
		return protocol.Transfer{}, e
	}
	f, e := os.Open(o.LocalPath)
	if e != nil {
		return protocol.Transfer{}, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil {
		return protocol.Transfer{}, e
	}
	hsh := sha256.New()
	if _, e = io.Copy(hsh, f); e != nil {
		return protocol.Transfer{}, e
	}
	rid := o.RequestID
	if rid == "" {
		rid = "upload-" + newID()
	}
	mode := o.Mode
	if mode == "" {
		mode = "create"
	}
	body := map[string]any{"request_id": rid, "device_id": o.DeviceID, "route": o.Route, "profile": o.Profile, "direction": "upload", "path": o.RemotePath, "write_mode": mode, "source_sha256": hex.EncodeToString(hsh.Sum(nil)), "size": st.Size()}
	if o.ExpectedSHA256 != "" {
		body["expected_sha256"] = o.ExpectedSHA256
	}
	var t protocol.Transfer
	if e = c.Call(ctx, "POST", "/v1/transfers", body, &t); e != nil {
		return t, e
	}
	if t.State == "succeeded" {
		return t, nil // Recover a final reply lost after the broker stored it.
	}
	if t.State != "staged" {
		return t, fmt.Errorf("upload state %s: %s", t.State, t.Error)
	}
	if _, e = f.Seek(t.Offset, io.SeekStart); e != nil {
		return t, e
	}
	buf := make([]byte, protocol.MaxChunkSize)
	for t.Offset < t.Size {
		// Each ack carries the endpoint's authoritative staged offset, so the
		// read cursor follows it rather than walking on independently. After a
		// broker restart the persisted offset can sit BEHIND the bytes the
		// endpoint already has; the endpoint then dedupes the replay and its
		// ack jumps ahead. Without this realignment the client would keep
		// reading from the stale local position and write correct-looking
		// bytes at the wrong offsets, failing the final hash check.
		if _, e = f.Seek(t.Offset, io.SeekStart); e != nil {
			return t, e
		}
		n, e := io.ReadFull(f, buf)
		if e != nil && e != io.EOF && e != io.ErrUnexpectedEOF {
			return t, e
		}
		if n == 0 {
			return t, errors.New("local file shrank below the declared size")
		}
		chunk := map[string]any{"offset": t.Offset, "data": buf[:n]}
		if e = c.Call(ctx, "POST", "/v1/transfers/"+url.PathEscape(t.ID)+"/chunk", chunk, &t); e != nil {
			return t, fmt.Errorf("upload interrupted at offset %d: %w (resume with request_id %s)", t.Offset, e, rid)
		}
		if t.Error != "" {
			return t, fmt.Errorf("chunk at offset %d rejected: %s", t.Offset, t.Error)
		}
	}
	if e = c.Call(ctx, "POST", "/v1/transfers/"+url.PathEscape(t.ID)+"/final", nil, &t); e != nil {
		return t, e
	}
	if t.State != "succeeded" {
		return t, fmt.Errorf("upload %s: %s", t.State, t.Error)
	}
	return t, nil
}

// TransferDownload pulls RemotePath into LocalPath. The bytes land in a
// `.tendril-part` file, are verified against the endpoint-pinned hash and
// placed exclusively only on success; an existing target is never overwritten.
func (c *Client) TransferDownload(ctx context.Context, o TransferOptions) (protocol.Transfer, error) {
	if e := o.validate(false); e != nil {
		return protocol.Transfer{}, e
	}
	part := o.LocalPath + ".tendril-part"
	rid := o.RequestID
	if rid == "" {
		if _, e := os.Stat(part); e == nil {
			return protocol.Transfer{}, fmt.Errorf("a partial download exists at %s; resume with the request_id from the previous run or delete the partial file", part)
		}
		rid = "download-" + newID()
	}
	body := map[string]any{"request_id": rid, "device_id": o.DeviceID, "route": o.Route, "profile": o.Profile, "direction": "download", "path": o.RemotePath}
	var t protocol.Transfer
	if e := c.Call(ctx, "POST", "/v1/transfers", body, &t); e != nil {
		return t, e
	}
	if t.State != "staged" && t.State != "succeeded" {
		return t, fmt.Errorf("download state %s: %s", t.State, t.Error)
	}
	if _, e := os.Lstat(o.LocalPath); e == nil {
		if t.State == "succeeded" && verifyDownloadedFile(o.LocalPath, t) == nil {
			return t, nil // A prior invocation placed these exact verified bytes.
		}
		return t, fmt.Errorf("TRANSFER_TARGET_EXISTS: %s already exists; the download would overwrite it, so delete it first or choose another path", o.LocalPath)
	} else if !os.IsNotExist(e) {
		return t, e
	}
	flags := os.O_WRONLY
	if t.State == "staged" {
		flags |= os.O_CREATE
	}
	f, e := os.OpenFile(part, flags, 0600)
	if e != nil {
		return t, e
	}
	defer f.Close()
	if st, e := f.Stat(); e == nil && st.Size() > t.Size {
		if e = f.Truncate(t.Size); e != nil {
			return t, e
		}
	}
	offset := int64(0)
	if st, e := f.Stat(); e == nil {
		offset = st.Size()
	}
	for t.State == "staged" && offset < t.Size {
		u := c.URL + "/v1/transfers/" + url.PathEscape(t.ID) + "/data?offset=" + strconv.FormatInt(offset, 10)
		req, e := http.NewRequestWithContext(ctx, "GET", u, nil)
		if e != nil {
			return t, e
		}
		req.Header.Set("Authorization", "Bearer "+c.Token)
		res, e := c.HTTP.Do(req)
		if e != nil {
			return t, fmt.Errorf("download interrupted at offset %d: %w (resume with request_id %s)", offset, e, rid)
		}
		data, e := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode >= 300 {
			return t, fmt.Errorf("download interrupted at offset %d: broker %d: %s (resume with request_id %s)", offset, res.StatusCode, strings.TrimSpace(string(data)), rid)
		}
		if e != nil {
			return t, fmt.Errorf("download interrupted at offset %d: %w (resume with request_id %s)", offset, e, rid)
		}
		if len(data) == 0 {
			break
		}
		if _, e = f.WriteAt(data, offset); e != nil {
			return t, e
		}
		offset += int64(len(data))
	}
	if e = f.Sync(); e != nil {
		return t, e
	}
	if e = f.Close(); e != nil {
		return t, e
	}
	// Check the local bytes before finalizing the endpoint side. A damaged
	// partial must remain recoverable instead of completing a bad local copy.
	if e = verifyDownloadedFile(part, t); e != nil {
		return t, e
	}
	if t.State != "succeeded" {
		if e = c.Call(ctx, "POST", "/v1/transfers/"+url.PathEscape(t.ID)+"/final", nil, &t); e != nil {
			return t, e
		}
		if t.State != "succeeded" {
			return t, fmt.Errorf("download %s: %s (partial bytes kept at %s)", t.State, t.Error, part)
		}
	}
	// The partial lives beside the destination, so an exclusive hard link can
	// place it without the exists-then-rename race on Windows and Unix alike.
	// Unsupported filesystems fail safely with the verified partial retained.
	if e = os.Link(part, o.LocalPath); e != nil {
		if os.IsExist(e) {
			return t, fmt.Errorf("TRANSFER_TARGET_EXISTS: destination appeared during download; verified bytes kept at %s", part)
		}
		return t, fmt.Errorf("TRANSFER_PLACEMENT: exclusive placement failed; verified bytes kept at %s: %w", part, e)
	}
	if e = os.Remove(part); e != nil {
		return t, fmt.Errorf("download placed successfully; partial-link cleanup failed: %w", e)
	}
	return t, nil
}

func verifyDownloadedFile(path string, t protocol.Transfer) error {
	info, e := os.Lstat(path)
	if e != nil {
		return e
	}
	if !info.Mode().IsRegular() || info.Size() != t.Size {
		return fmt.Errorf("TRANSFER_HASH_MISMATCH: local file type or size differs from pinned source; bytes kept at %s", path)
	}
	vf, e := os.Open(path)
	if e != nil {
		return e
	}
	defer vf.Close()
	hsh := sha256.New()
	if _, e = io.Copy(hsh, vf); e != nil {
		return e
	}
	if got := hex.EncodeToString(hsh.Sum(nil)); got != t.SourceSHA256 {
		return fmt.Errorf("TRANSFER_HASH_MISMATCH: local bytes hash %s but the endpoint pinned %s (bytes kept at %s)", got, t.SourceSHA256, path)
	}
	return nil
}

func newID() string {
	b := make([]byte, 16)
	if _, e := rand.Read(b); e != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b)
}
