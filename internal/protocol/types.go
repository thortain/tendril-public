// Package protocol defines the versioned Tendril MVP wire and API contract.
package protocol

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/thortain/tendril-public/internal/buildinfo"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

const Version = "0.1"

// BuildVersion is the release identity of these binaries (stamp it at
// build time with -ldflags "-X github.com/thortain/tendril-public/internal/protocol.BuildVersion=...").
// It is reported by endpoints at connect and shown in device lists; the
// wire compatibility gate uses Version, not this.
var BuildVersion = "0.1.0-dev"

const MaxContent = 256 * 1024
const MaxOutput = 256 * 1024

type Config struct {
	Broker     string `json:"broker"`
	ServerName string `json:"server_name"`
	CAFile     string `json:"ca_file"`
	CertFile   string `json:"cert_file"`
	KeyFile    string `json:"key_file"`
	TokenFile  string `json:"token_file,omitempty"`
	StateDir   string `json:"state_dir"`
	// PresenceFile is an optional non-secret status export in an operator-owned directory.
	PresenceFile string   `json:"presence_file,omitempty"`
	DeviceID     string   `json:"device_id"`
	Name         string   `json:"name"`
	Route        string   `json:"route"`
	Profile      string   `json:"profile"`
	Capabilities []string `json:"capabilities"`
	ADBPath      string   `json:"adb_path,omitempty"`
	ADBSerial    string   `json:"adb_serial,omitempty"`
	// ADBWirelessSerial opts into paired TLS discovery pinned to ro.serialno.
	// It is mutually exclusive with the fixed adb_serial selector.
	ADBWirelessSerial string `json:"adb_wireless_serial,omitempty"`
	// Defaults to the current account's .android/adb_known_hosts.pb. Override
	// when the existing ADB server runs under a different, authorized account.
	ADBKnownHostsFile string `json:"adb_known_hosts_file,omitempty"`
	// JournalRetentionHours bounds how long terminal, broker-acknowledged
	// replay records are kept on the endpoint. Zero selects the default of
	// 720 hours (30 days); non-terminal or unacknowledged records persist.
	JournalRetentionHours int `json:"journal_retention_hours,omitempty"`
	// AllowBrokerChange lets an endpoint accept a different broker identity
	// behind the same CA (documented restore/replacement remedy); without it,
	// an identity change is refused until the operator decides.
	AllowBrokerChange bool `json:"allow_broker_change,omitempty"`
}
type Identity struct {
	Account     string `json:"account"`
	UID         string `json:"uid,omitempty"`
	OS          string `json:"os"`
	Arch        string `json:"arch"`
	Hostname    string `json:"hostname"`
	Home        string `json:"home"`
	PID         int    `json:"pid"`
	Supervision string `json:"supervision"`
}
type UpdaterStatus struct {
	// Independent is set only by the broker for a fresh supervisor stream.
	Independent   bool              `json:"independent,omitempty"`
	Installation  bool              `json:"installation,omitempty"`
	ManualOnly    bool              `json:"manual_only,omitempty"`
	RecoveryReady bool              `json:"recovery_ready,omitempty"`
	ErrorCode     string            `json:"error_code,omitempty"`
	Available     bool              `json:"available"`
	State         string            `json:"state"`
	CheckedAt     time.Time         `json:"checked_at,omitempty"`
	Result        string            `json:"result,omitempty"`
	AttemptID     string            `json:"attempt_id,omitempty"`
	Updated       time.Time         `json:"updated"`
	Progress      *UpdateProgress   `json:"progress,omitempty"`
	Health        *SupervisorHealth `json:"health,omitempty"`
}

// SupervisorHealth describes local process supervision, separately from the
// update result and broker connectivity. No command, path or error text.
type SupervisorHealth struct {
	State        string    `json:"state"`
	Attempts     uint64    `json:"recovery_attempts"`
	Reason       string    `json:"reason,omitempty"`
	LastRecovery time.Time `json:"last_recovery,omitempty"`
	NextRetry    time.Time `json:"next_retry,omitempty"`
}

func SafeSupervisorHealth(h *SupervisorHealth) *SupervisorHealth {
	if h == nil {
		return nil
	}
	switch h.State {
	case "starting", "connected", "connecting", "not_reporting", "unresponsive", "backoff":
	default:
		return nil
	}
	switch h.Reason {
	case "", "process_exit", "heartbeat_stalled", "start_failed":
	default:
		return nil
	}
	v := *h
	return &v
}

// UpdateProgress reports observed work, not an elapsed-time estimate. Byte counts
// refer only to a signed artifact being downloaded. Completion comes from Result.
type UpdateProgress struct {
	Stage      string `json:"stage"`
	BytesDone  int64  `json:"bytes_done,omitempty"`
	BytesTotal int64  `json:"bytes_total,omitempty"`
}

// SafeUpdaterStatus admits only the fixed public status vocabulary and a broker job ID.
func SafeUpdaterStatus(s *UpdaterStatus) *UpdaterStatus {
	if s == nil || (s.State != "ready" && s.State != "checking") || (s.Result != "" && s.Result != "up_to_date" && s.Result != "updated" && s.Result != "failed" && s.Result != "unknown") {
		return nil
	}
	if s.AttemptID != "" {
		if len(s.AttemptID) != 32 {
			return nil
		}
		b, err := hex.DecodeString(s.AttemptID)
		if err != nil || hex.EncodeToString(b) != s.AttemptID {
			return nil
		}
	}
	copy := *s
	copy.Health = SafeSupervisorHealth(s.Health)
	copy.Progress = nil
	if p := s.Progress; p != nil && s.State == "checking" {
		progress := *p
		switch p.Stage {
		case "checking", "verifying", "waiting", "installing", "reconnecting", "rolling_back":
			progress.BytesDone, progress.BytesTotal = 0, 0
			copy.Progress = &progress
		case "downloading":
			if p.BytesTotal > 0 && p.BytesTotal <= 256<<20 && p.BytesDone >= 0 && p.BytesDone <= p.BytesTotal {
				copy.Progress = &progress
			}
		}
	}
	switch copy.ErrorCode {
	case "", "UPDATE_EXPIRED", "UPDATE_BUSY", "UPDATE_RECOVERY_BLOCKED", "UPDATE_FAILED":
	default:
		copy.ErrorCode = "UPDATE_FAILED"
	}
	return &copy
}

type NotificationStatus struct {
	Available bool      `json:"available"`
	SessionID string    `json:"session_id,omitempty"`
	Reason    string    `json:"reason,omitempty"`
	Updated   time.Time `json:"updated"`
}

func SafeNotificationStatus(s *NotificationStatus) *NotificationStatus {
	if s == nil {
		return nil
	}
	if s.Available {
		b, e := hex.DecodeString(s.SessionID)
		if len(s.SessionID) != 32 || e != nil || hex.EncodeToString(b) != s.SessionID {
			return nil
		}
		if s.Reason != "" {
			return nil
		}
	} else if s.SessionID != "" || (s.Reason != "unsupported" && s.Reason != "no_session" && s.Reason != "companion_unavailable" && s.Reason != "provider_unavailable" && s.Reason != "permission_denied") {
		return nil
	}
	v := *s
	return &v
}

type Device struct {
	Notification *NotificationStatus `json:"notification,omitempty"`
	Updater      *UpdaterStatus      `json:"updater,omitempty"`
	Build        *buildinfo.Info     `json:"build,omitempty"`
	ID           string              `json:"device_id"`
	Name         string              `json:"name"`
	Route        string              `json:"route"`
	Profile      string              `json:"profile"`
	Capabilities []string            `json:"capabilities"`
	Identity     Identity            `json:"identity"`
	Online       bool                `json:"online"`
	LastSeen     time.Time           `json:"last_seen"`
	Revoked      bool                `json:"revoked"`
	// CredentialID changes at each completed enrollment, including same-key
	// re-enrollment. PublicKeySHA256 binds that generation to the device key.
	// Legacy migrations retain an empty generation and explicitly pin the key.
	CredentialID    string `json:"credential_id,omitempty"`
	PublicKeySHA256 string `json:"public_key_sha256,omitempty"`
	// Version is the BuildVersion the endpoint last announced at connect;
	// empty for endpoints older than version reporting.
	Version string `json:"version,omitempty"`
	// CertNotAfter is the broker's view of the device certificate's expiry
	// (recorded at enrollment and on each in-flight renewal). It is
	// metadata for operators, never an authentication decision.
	CertNotAfter time.Time `json:"cert_not_after,omitempty"`
}
type Request struct {
	Recover             bool              `json:"recover,omitempty"`
	Version             string            `json:"version"`
	RequestID           string            `json:"request_id"`
	DeviceID            string            `json:"device_id"`
	Route               string            `json:"route"`
	Profile             string            `json:"profile"`
	Operation           string            `json:"operation"`
	NotificationSession string            `json:"notification_session,omitempty"`
	NotificationTitle   string            `json:"notification_title,omitempty"`
	NotificationMessage string            `json:"notification_message,omitempty"`
	Executable          string            `json:"executable,omitempty"`
	Args                []string          `json:"args,omitempty"`
	Cwd                 string            `json:"cwd,omitempty"`
	Env                 map[string]string `json:"env,omitempty"`
	Path                string            `json:"path,omitempty"`
	Content             []byte            `json:"content,omitempty"`
	WriteMode           string            `json:"write_mode,omitempty"`
	ExpectedSHA256      string            `json:"expected_sha256,omitempty"`
	TimeoutMS           int               `json:"timeout_ms"`
	QueueIfOffline      bool              `json:"queue_if_offline,omitempty"`
	QueueTTLMS          int               `json:"queue_ttl_ms,omitempty"`
}

func invalidNotificationText(s string, multiline bool) bool {
	if strings.TrimSpace(s) == "" {
		return true
	}
	for _, c := range s {
		if (c < 32 || c == 127 || (c >= 0x80 && c <= 0x9f)) && !(multiline && (c == '\n' || c == '\t')) {
			return true
		}
	}
	return false
}
func (r Request) Validate() error {
	if r.Recover && r.Operation != "agent.update" {
		return fmt.Errorf("INVALID_RECOVERY_REQUEST")
	}
	b, err := json.Marshal(r)
	if err != nil || len(b) > 512*1024 {
		return fmt.Errorf("RESOURCE_LIMIT: request exceeds 512 KiB")
	}
	if r.Version != Version {
		return fmt.Errorf("PROTOCOL_MISMATCH")
	}
	if r.RequestID == "" || len(r.RequestID) > 128 || r.DeviceID == "" || r.Route == "" || r.Profile == "" {
		return fmt.Errorf("EXPLICIT_TARGET_REQUIRED")
	}
	if r.TimeoutMS < 100 || r.TimeoutMS > 3600000 {
		return fmt.Errorf("TIMEOUT_RANGE: 100..3600000 ms")
	}
	if r.QueueTTLMS != 0 && !r.QueueIfOffline {
		return fmt.Errorf("QUEUE_TTL_REQUIRES_OPT_IN: queue_ttl_ms requires queue_if_offline")
	}
	if r.QueueIfOffline && (r.QueueTTLMS < 0 || r.QueueTTLMS > 86400000) {
		return fmt.Errorf("QUEUE_TTL_RANGE: 0..86400000 ms (0 selects the broker default)")
	}
	switch r.Operation {
	case "notification.send":
		if r.TimeoutMS > 30000 {
			return fmt.Errorf("NOTIFICATION_TIMEOUT_RANGE")
		}
		status := SafeNotificationStatus(&NotificationStatus{Available: true, SessionID: r.NotificationSession})
		if status == nil || !utf8.ValidString(r.NotificationTitle) || !utf8.ValidString(r.NotificationMessage) || len(utf16.Encode([]rune(r.NotificationTitle))) < 1 || len(utf16.Encode([]rune(r.NotificationTitle))) > 60 || len(utf16.Encode([]rune(r.NotificationMessage))) < 1 || len(utf16.Encode([]rune(r.NotificationMessage))) > 240 || invalidNotificationText(r.NotificationTitle, false) || invalidNotificationText(r.NotificationMessage, true) || r.QueueIfOffline || r.QueueTTLMS != 0 || r.Executable != "" || len(r.Args) != 0 || r.Cwd != "" || len(r.Env) != 0 || r.Path != "" || len(r.Content) != 0 || r.WriteMode != "" || r.ExpectedSHA256 != "" {
			return fmt.Errorf("INVALID_NOTIFICATION_REQUEST")
		}
	case "agent.update":
		if r.QueueIfOffline || r.QueueTTLMS != 0 || r.Executable != "" || len(r.Args) != 0 || r.Cwd != "" || len(r.Env) != 0 || r.Path != "" || len(r.Content) != 0 || r.WriteMode != "" || r.ExpectedSHA256 != "" {
			return fmt.Errorf("INVALID_UPDATE_REQUEST")
		}
	case "exec":
		if r.Executable == "" {
			return fmt.Errorf("EXECUTABLE_REQUIRED")
		}
	case "files.read", "files.stat", "files.list":
		if r.Path == "" {
			return fmt.Errorf("PATH_REQUIRED")
		}
	case "files.write":
		if r.Path == "" || len(r.Content) > MaxContent {
			return fmt.Errorf("INVALID_FILE_WRITE")
		}
		if r.WriteMode != "create" && r.WriteMode != "replace" {
			return fmt.Errorf("UNSUPPORTED_GUARANTEE: MVP supports explicit create or replace only")
		}
		if r.ExpectedSHA256 != "" {
			if r.WriteMode != "replace" {
				return fmt.Errorf("UNSUPPORTED_GUARANTEE: expected_sha256 applies to replace mode only")
			}
			if len(r.ExpectedSHA256) != 64 {
				return fmt.Errorf("INVALID_FILE_WRITE: expected_sha256 must be 64 lowercase hex digits")
			}
			if _, e := hex.DecodeString(r.ExpectedSHA256); e != nil {
				return fmt.Errorf("INVALID_FILE_WRITE: expected_sha256 must be 64 lowercase hex digits")
			}
		}
	default:
		return fmt.Errorf("CAPABILITY_UNSUPPORTED")
	}
	return nil
}
func Digest(v any) string {
	b, _ := json.Marshal(v)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
func CapabilityAllowed(c []string, op string) bool {
	if op == "agent.update" || op == "notification.send" {
		op = "exec"
	}
	for _, v := range c {
		if v == op {
			return true
		}
	}
	return false
}
func Terminal(s string) bool {
	switch s {
	case "succeeded", "failed", "cancelled", "timed_out", "expired", "outcome_unknown":
		return true
	}
	return false
}

type Result struct {
	ExitCode    *int        `json:"exit_code,omitempty"`
	Stdout      []byte      `json:"stdout,omitempty"`
	Stderr      []byte      `json:"stderr,omitempty"`
	Encoding    string      `json:"encoding"`
	Truncated   bool        `json:"truncated"`
	Error       string      `json:"error,omitempty"`
	SHA256      string      `json:"sha256,omitempty"`
	Content     []byte      `json:"content,omitempty"`
	Size        int64       `json:"size,omitempty"`
	Entries     []FileEntry `json:"entries,omitempty"`
	Termination string      `json:"termination,omitempty"`
}
type FileEntry struct {
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	IsDir bool   `json:"is_dir"`
}
type Job struct {
	// Supervisor jobs are never delivered/replayed to an endpoint executor.
	Supervisor         bool      `json:"supervisor,omitempty"`
	InstallationUpdate bool      `json:"installation_update,omitempty"`
	AcceptedAt         time.Time `json:"accepted_at,omitzero"`
	StartedAt          time.Time `json:"started_at,omitzero"`
	FinishedAt         time.Time `json:"finished_at,omitzero"`
	// DispatchState belongs to the broker: never means no send has been
	// attempted, issued is persisted before delivery, empty is legacy/unknown.
	DispatchState string `json:"dispatch_state,omitempty"`
	// RecoveryPending is broker-owned: a nonterminal journal record recovered
	// after restore is quarantined until its endpoint reports a terminal result.
	RecoveryPending bool `json:"recovery_pending,omitempty"`
	// HistoryPruned denotes retained outcome metadata without full output. An
	// endpoint receipt retains the original Request to verify its digest; the
	// broker also removes executable request fields from its receipt cache.
	HistoryPruned         bool      `json:"history_pruned,omitempty"`
	ResultDigest          string    `json:"result_digest,omitempty"`
	ID                    string    `json:"job_id"`
	Digest                string    `json:"digest"`
	Request               Request   `json:"request"`
	State                 string    `json:"state"`
	Seq                   uint64    `json:"record_seq"`
	Created               time.Time `json:"created"`
	Updated               time.Time `json:"updated"`
	Expires               time.Time `json:"expires"`
	Identity              Identity  `json:"identity"`
	Result                Result    `json:"result"`
	CancellationRequested bool      `json:"cancellation_requested"`
	// AckSeq records the highest record sequence the broker acknowledged.
	// Only the endpoint journal sets it; it bounds which terminal records are
	// safe to prune (the broker provably received them).
	AckSeq uint64 `json:"acked_seq,omitempty"`
}

// SessionFrame is the multiplexed payload of kind "session" messages:
// interactive terminal channels, deliberately outside the durable journal
// (a reconnect ends sessions; it never replays keystrokes).
// SessionStatus is the broker's read-only view of one live terminal
// session (never journal-backed).
// SessionCapacity is the broker's terminal-relay accounting. in_use counts
// table entries, including sessions already closed but not yet drained by a
// poller: closing a terminal does not release its slot until a poller observes
// the close, or the idle sweep reaps it. awaiting_drain is the part of in_use
// that is no longer a live shell, which is why the operator list can look
// shorter than a "table full" refusal.
type SessionCapacity struct {
	Capacity           int `json:"capacity"`
	InUse              int `json:"in_use"`
	AwaitingDrain      int `json:"awaiting_drain"`
	Available          int `json:"available"`
	IdleTimeoutSeconds int `json:"idle_timeout_seconds"`
}

type SessionStatus struct {
	SessionID     string `json:"session_id"`
	DeviceID      string `json:"device_id"`
	Route         string `json:"route"`
	IdleSeconds   int64  `json:"idle_seconds"`
	DroppedOutput int64  `json:"dropped_output"`
	Outstanding   int    `json:"outstanding_output_frames"`
	Closed        bool   `json:"closed"`
	Closing       bool   `json:"closing,omitempty"`
}

type SessionFrame struct {
	ID    string `json:"session_id"`
	Op    string `json:"op"` // open, open-ack, input, output, resize, close, closed, error
	Shell string `json:"shell,omitempty"`
	Cols  int32  `json:"cols,omitempty"`
	Rows  int32  `json:"rows,omitempty"`
	Exit  int32  `json:"exit,omitempty"`
	Error string `json:"error,omitempty"`
}

type Message struct {
	ReleaseFile string `json:"release_file,omitempty"`
	// JournalReceipts is negotiated in welcome before endpoint compaction.
	JournalReceipts bool          `json:"journal_receipts,omitempty"`
	Version         string        `json:"version"`
	Kind            string        `json:"kind"`
	Device          *Device       `json:"device,omitempty"`
	Job             *Job          `json:"job,omitempty"`
	JobID           string        `json:"job_id,omitempty"`
	Seq             uint64        `json:"record_seq,omitempty"`
	Epoch           string        `json:"epoch,omitempty"`
	BrokerID        string        `json:"broker_id,omitempty"`
	Transfer        *Transfer     `json:"transfer,omitempty"`
	Session         *SessionFrame `json:"session,omitempty"`
	Data            []byte        `json:"data,omitempty"`
	// CertPEM carries a reissued device certificate on a "cert" frame
	// (response to the endpoint's "renew" request on its own mTLS stream).
	CertPEM string `json:"cert_pem,omitempty"`
}

// JobSummary is a bounded list view of a retained job for dashboards and
// recent-activity queries. It excludes request content, captured bytes and
// file listings so many summaries stay small; the full Job remains the
// source of truth via GET /v1/jobs/<id>.
type JobSummary struct {
	HistoryPruned         bool      `json:"history_pruned,omitempty"`
	AcceptedAt            time.Time `json:"accepted_at,omitzero"`
	StartedAt             time.Time `json:"started_at,omitzero"`
	FinishedAt            time.Time `json:"finished_at,omitzero"`
	Expires               time.Time `json:"expires,omitzero"`
	TimeoutMS             int       `json:"timeout_ms,omitempty"`
	ID                    string    `json:"job_id"`
	RequestID             string    `json:"request_id"`
	DeviceID              string    `json:"device_id"`
	Route                 string    `json:"route"`
	Profile               string    `json:"profile"`
	Operation             string    `json:"operation"`
	Executable            string    `json:"executable"`
	Path                  string    `json:"path"`
	State                 string    `json:"state"`
	Created               time.Time `json:"created"`
	Updated               time.Time `json:"updated"`
	CancellationRequested bool      `json:"cancellation_requested"`
	// Termination is the endpoint's own statement about how the process ended
	// (or why it cannot be known), carried so a list view can distinguish "the
	// endpoint proved the process stopped" from a settled state with no such
	// observation. Empty means no observation was recorded.
	Termination string `json:"termination,omitempty"`
	ExitCode    *int   `json:"exit_code,omitempty"`
	Error       string `json:"error"`
	Truncated   bool   `json:"truncated"`
	StdoutBytes int    `json:"stdout_bytes"`
	StderrBytes int    `json:"stderr_bytes"`
}

type Enrollment struct {
	Token string `json:"token"`
	CSR   []byte `json:"csr"`
}
type EnrollmentResult struct {
	Device      Device `json:"device"`
	Certificate []byte `json:"certificate"`
}
