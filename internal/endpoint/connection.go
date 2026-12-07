package endpoint

import (
	"context"
	"fmt"
	"github.com/thortain/tendril-public/internal/buildinfo"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/thortain/tendril-public/internal/presenceinfo"
	"github.com/thortain/tendril-public/internal/protocol"
	"google.golang.org/grpc"
)

type journalReplay struct {
	started  time.Time
	pending  map[string]uint64
	progress presenceinfo.ReplayProgress
}

func (r *runner) replayJournal(started time.Time, send func(protocol.Job) error) error {
	jobs := r.snapshots()
	p := &journalReplay{started: started, pending: make(map[string]uint64), progress: presenceinfo.ReplayProgress{Total: len(jobs)}}
	r.mu.Lock()
	r.replay = p
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.replay = nil
		r.mu.Unlock()
	}()
	for _, job := range jobs {
		r.mu.Lock()
		p.pending[job.ID] = job.Seq
		r.mu.Unlock()
		if err := send(job); err != nil {
			return err
		}
	}
	return nil
}

func (r *runner) session(ctx context.Context, conn *grpc.ClientConn) error {
	sessionStarted := time.Now().UTC()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// A device stream ending ends every terminal session: sessions are not
	// journaled and are never replayed, only closed and re-opened.
	defer r.closeAllSessions()
	if r.config.Route == "adb" {
		identity, err := adbIdentity(ctx, r.config)
		if err != nil {
			return err
		}
		r.mu.Lock()
		r.identity = identity
		r.mu.Unlock()
	}
	stream, err := protocol.Connect(ctx, conn)
	if err != nil {
		return err
	}
	build := buildinfo.Current(protocol.BuildVersion)
	device := protocol.Device{Build: &build, Updater: r.updaterStatus(), Notification: r.notificationStatus(), ID: r.config.DeviceID, Name: r.config.Name, Route: r.config.Route, Profile: r.config.Profile, Capabilities: r.config.Capabilities, Identity: r.identity, Version: protocol.BuildVersion}
	if err = protocol.Send(stream, protocol.Message{Kind: "hello", Device: &device}); err != nil {
		return err
	}
	welcome, err := protocol.Recv(stream)
	if err != nil {
		return err
	}
	if welcome.Version != protocol.Version || welcome.Kind != "welcome" || welcome.Epoch == "" {
		return fmt.Errorf("PROTOCOL_MISMATCH: welcome required")
	}
	if e := rememberBrokerID(r.config, welcome.BrokerID); e != nil {
		return e
	}
	epoch := welcome.Epoch
	r.mu.Lock()
	r.journalReceipts = welcome.JournalReceipts
	hasReceipts := len(r.journal.receipts) != 0
	r.mu.Unlock()
	if hasReceipts && !welcome.JournalReceipts {
		return fmt.Errorf("BROKER_RECEIPT_SUPPORT_REQUIRED: preserve journal; upgrade broker before reconnecting")
	}
	type received struct {
		message protocol.Message
		err     error
	}
	// Drain acknowledgements while replaying the retained journal. Waiting to
	// receive until replay finishes can deadlock gRPC stream flow control.
	incoming := make(chan received, 2*maxJobs+64)
	go func() {
		for {
			m, e := protocol.Recv(stream)
			if e == nil && (m.Version != protocol.Version || (m.Epoch != "" && m.Epoch != epoch)) {
				e = fmt.Errorf("PROTOCOL_MISMATCH: broker message version or epoch")
			}
			if e == nil && m.Kind == "ack" {
				r.markAck(m.JobID, m.Seq, sessionStarted)
				continue
			}
			select {
			case incoming <- received{m, e}:
			case <-ctx.Done():
				return
			}
			if e != nil {
				return
			}
		}
	}()
	sent := map[string]uint64{}
	sendJob := func(j protocol.Job) error {
		if err := protocol.Send(stream, protocol.Message{Kind: "record", Job: &j, Epoch: epoch}); err != nil {
			return err
		}
		sent[j.ID] = j.Seq
		return nil
	}
	if err = r.replayJournal(sessionStarted, sendJob); err != nil {
		return err
	}
	if err = protocol.Send(stream, protocol.Message{Kind: "ready", Epoch: epoch}); err != nil {
		return err
	}
	log.Printf("registered with broker: device=%s route=%s epoch=%s", device.ID, r.config.Route, epoch)
	r.setPresenceConnected(true)
	r.mu.Lock()
	r.notificationEpoch = epoch
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		if r.notificationEpoch == epoch {
			r.notificationEpoch = ""
		}
		r.mu.Unlock()
		r.setPresenceConnected(false)
	}()
	r.mu.Lock()
	r.lastRegistered = time.Now().UTC()
	r.mu.Unlock()
	availability := time.NewTicker(5 * time.Second)
	defer availability.Stop()
	journalPrune := time.NewTicker(time.Hour)
	defer journalPrune.Stop()
	renewTick := time.NewTicker(6 * time.Hour)
	defer renewTick.Stop()
	// Heartbeats exist so an idle stream keeps moving: private-network
	// address translations drop silent flows, and a single upstream frame
	// every 30s keeps the NAT path warm while also exercising the broker's
	// stream checks (version, epoch, revocation) on an idle connection.
	beat := time.NewTicker(30 * time.Second)
	defer beat.Stop()
	requestRenew := func() error {
		if r.certs == nil || !r.certs.window() {
			return nil
		}
		return protocol.Send(stream, protocol.Message{Kind: "renew", Version: protocol.Version, Epoch: epoch})
	}
	if e := requestRenew(); e != nil {
		return e
	}
	for {
		select {
		case <-journalPrune.C:
			r.prune()
		case <-renewTick.C:
			if e := requestRenew(); e != nil {
				return e
			}
		case <-beat.C:
			if e := protocol.Send(stream, protocol.Message{Kind: "heartbeat", Version: protocol.Version, Epoch: epoch}); e != nil {
				return e
			}
		case <-availability.C:
			if err = protocol.Send(stream, protocol.Message{Kind: "updater-status", Device: &protocol.Device{Updater: r.updaterStatus(), Notification: r.notificationStatus()}, Epoch: epoch}); err != nil {
				return err
			}
			if r.updateReady() {
				return errUpdateDrain
			}
			if r.config.Route == "adb" {
				if err := adbAvailable(ctx, r.config); err != nil {
					return err
				}
			}
		case <-ctx.Done():
			return ctx.Err()
		case err := <-r.fatal:
			select {
			case r.fatal <- err:
			default:
			}
			return err
		case sm := <-r.sessionOut:
			sm.Epoch = epoch
			if err = protocol.Send(stream, sm); err != nil {
				return err
			}
		case <-r.changed:
			for _, job := range r.snapshots() {
				if job.Seq > sent[job.ID] {
					if err = sendJob(job); err != nil {
						return err
					}
				}
			}
		case received := <-incoming:
			if received.err != nil {
				return received.err
			}
			m := received.message
			if m.Version != protocol.Version {
				return fmt.Errorf("PROTOCOL_MISMATCH")
			}
			if m.Epoch != "" && m.Epoch != epoch {
				return fmt.Errorf("STALE_CONNECTION_EPOCH")
			}
			switch m.Kind {
			case "job":
				if m.Job == nil {
					return fmt.Errorf("INVALID_JOB")
				}
				job, e := r.accept(*m.Job)
				if e != nil {
					return e
				}
				if job != nil {
					if err = sendJob(*job); err != nil {
						return err
					}
				}
			case "cancel":
				if err = r.cancelJob(m.JobID); err != nil {
					return err
				}
			case "ack": // Acknowledgements mark retention; they never delete IDs here.
				r.markAck(m.JobID, m.Seq, sessionStarted)
			case "cert":
				if len(m.CertPEM) == 0 {
					return fmt.Errorf("INVALID_CERTIFICATE")
				}
				if e := r.certs.applyPEM([]byte(m.CertPEM)); e != nil {
					return e
				}
			case "session":
				if m.Session == nil {
					return fmt.Errorf("INVALID_SESSION")
				}
				r.handleSession(*m.Session, m.Data)
			case "transfer-open", "transfer-chunk", "transfer-read", "transfer-final", "transfer-abort":
				if m.Transfer == nil {
					return fmt.Errorf("INVALID_TRANSFER")
				}
				ack, e := r.handleTransfer(m)
				if e != nil {
					return e
				}
				ack.Epoch = epoch
				if err = protocol.Send(stream, ack); err != nil {
					return err
				}
			default:
				return fmt.Errorf("UNKNOWN_MESSAGE_KIND")
			}
		}
	}
}

// rememberBrokerID fences duplicate broker identities behind one CA: the
// endpoint remembers the broker identity it last served and refuses one
// that changed unless allow_broker_change is set. Legacy brokers that
// announce no identity are accepted unchanged.
func rememberBrokerID(cfg protocol.Config, announced string) error {
	if announced == "" {
		return nil
	}
	path := filepath.Join(cfg.StateDir, "broker-id")
	prev, e := os.ReadFile(path)
	if e != nil && !os.IsNotExist(e) {
		return e
	}
	prevID := strings.TrimSpace(string(prev))
	if prevID != "" && prevID != announced && !cfg.AllowBrokerChange {
		return fmt.Errorf("BROKER_IDENTITY_MISMATCH: this endpoint last served broker %s; the CA now answers as %s. If this is an intentional restore or replacement, set allow_broker_change after verifying which broker is authoritative", prevID, announced)
	}
	if prevID != announced {
		if e := os.WriteFile(path, []byte(announced), 0600); e != nil {
			return e
		}
		if prevID != "" {
			log.Printf("broker identity change accepted: previous=%s new=%s", prevID, announced)
		}
	}
	return nil
}
