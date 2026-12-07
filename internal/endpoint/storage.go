package endpoint

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
)

const maxJobs = 1000
const maxJournalBytes int64 = 128 << 20
const maxRecordBytes int64 = 2 << 20

// Full results have a bounded working set. Acknowledged replay receipts are
// retained until their age expiry or physical storage is exhausted. Compaction
// replaces a file atomically; it never drops a retained identity.
type journal struct {
	dir          string
	sizes        map[string]int64
	total        int64
	retention    time.Duration
	receipts     map[string]int64
	receiptTotal int64
}

func openJournal(dir string, retentionHours int) (*journal, map[string]protocol.Job, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, nil, err
	}
	keep := 720 * time.Hour
	if retentionHours > 0 {
		keep = time.Duration(retentionHours) * time.Hour
	}
	j := &journal{dir: dir, sizes: map[string]int64{}, receipts: map[string]int64{}, retention: keep}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, err
	}
	jobs := map[string]protocol.Job{}
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return nil, nil, err
		}
		if info.Size() > maxRecordBytes {
			return nil, nil, fmt.Errorf("RESOURCE_LIMIT: journal exceeds configured cap")
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			return nil, nil, err
		}
		var job protocol.Job
		if err = json.Unmarshal(data, &job); err != nil {
			return nil, nil, fmt.Errorf("journal record invalid: %w", err)
		}
		if job.ID == "" || job.Digest != protocol.Digest(job.Request) || entry.Name() != recordName(job.ID) {
			return nil, nil, fmt.Errorf("journal record identity invalid")
		}
		if _, exists := jobs[job.ID]; exists {
			return nil, nil, fmt.Errorf("duplicate journal identity")
		}
		if job.HistoryPruned {
			if err := protocol.ValidateResultReceipt(job); err != nil || job.AckSeq != job.Seq {
				return nil, nil, fmt.Errorf("journal receipt invalid")
			}
			j.receipts[job.ID] = info.Size()
			j.receiptTotal += info.Size()
		} else {
			if job.ResultDigest != "" || len(j.sizes) >= maxJobs || j.total+info.Size() > maxJournalBytes {
				return nil, nil, fmt.Errorf("RESOURCE_LIMIT: journal full results exceed cap")
			}
			j.sizes[job.ID] = info.Size()
			j.total += info.Size()
		}
		jobs[job.ID] = job
	}
	// A journal cannot establish the fate of a previous OS process. Never spawn
	// recovered launch intent again, even when no result was recorded.
	for id, job := range jobs {
		if !protocol.Terminal(job.State) {
			switch job.State {
			case "accepted":
				job.State = "failed"
				job.Result.Error = "RESTART_BEFORE_LAUNCH: execution was not started"
			case "starting", "running":
				job.State = "outcome_unknown"
				job.Result.Error = "ENDPOINT_RESTART: prior execution outcome cannot be established"
			default:
				return nil, nil, fmt.Errorf("invalid journal state")
			}
			job.Seq++
			job.Updated = time.Now().UTC()
			if err := j.save(job); err != nil {
				return nil, nil, err
			}
			jobs[id] = job
		}
	}
	// Prune terminal records the broker provably acknowledged and that are
	// older than the replay-retention window. Non-terminal or unacknowledged
	// records are never pruned: they may still owe the broker an outcome.
	j.pruneLocked(jobs, time.Now().UTC(), j.retention)
	return j, jobs, nil
}

// pruneLocked removes terminal, broker-acknowledged records older than the
// retention window (relative to their last terminal update). Safe under both
// restart and replay semantics: the broker already stored the terminal record
// (it acknowledged it), and reconnect replay only promises retained records.
func (j *journal) pruneLocked(jobs map[string]protocol.Job, now time.Time, keep time.Duration) int {
	var doomed []string
	for id, job := range jobs {
		if reclaimable(job, now) && now.Sub(job.Updated) > keep {
			doomed = append(doomed, id)
		}
	}
	removed := 0
	for _, id := range doomed {
		if err := os.Remove(filepath.Join(j.dir, recordName(id))); err != nil && !os.IsNotExist(err) {
			continue
		}
		j.total -= j.sizes[id]
		j.receiptTotal -= j.receipts[id]
		delete(j.receipts, id)
		delete(j.sizes, id)
		delete(jobs, id)
		removed++
	}
	return removed
}

func reclaimable(job protocol.Job, now time.Time) bool {
	return protocol.Terminal(job.State) && job.State != "outcome_unknown" && !job.RecoveryPending && job.Seq > 0 && job.AckSeq == job.Seq && (job.Request.Operation != "agent.update" || !now.Before(job.Expires))
}

// makeRoomLocked is called with the runner mutex already held. Compact only as
// much as admission needs; protected work and storage failures still refuse.
func (j *journal) makeRoomLocked(jobs map[string]protocol.Job, now time.Time, compact bool) error {
	j.pruneLocked(jobs, now, j.retention)
	if j.canAccept(jobs) || !compact {
		return nil
	}
	var candidates []protocol.Job
	for _, job := range jobs {
		if !job.HistoryPruned && reclaimable(job, now) {
			candidates = append(candidates, job)
		}
	}
	sort.Slice(candidates, func(a, b int) bool {
		if candidates[a].Updated.Equal(candidates[b].Updated) {
			return candidates[a].ID < candidates[b].ID
		}
		return candidates[a].Updated.Before(candidates[b].Updated)
	})
	for _, old := range candidates {
		if j.canAccept(jobs) {
			break
		}
		job := protocol.ResultReceipt(old)
		data, err := json.Marshal(job)
		if err != nil {
			return err
		}
		if err := atomicWrite(filepath.Join(j.dir, recordName(job.ID)), data, 0600); err != nil {
			return err
		}
		j.total -= j.sizes[job.ID]
		delete(j.sizes, job.ID)
		j.receipts[job.ID] = int64(len(data))
		j.receiptTotal += int64(len(data))
		jobs[job.ID] = job
	}
	return nil
}

// markAck records that the broker received record sequence seq of a job.
func (j *journal) markAck(jobs map[string]protocol.Job, id string, seq uint64) error {
	job, ok := jobs[id]
	if !ok || job.AckSeq >= seq {
		return nil
	}
	if seq > job.Seq {
		return fmt.Errorf("INVALID_ACK_SEQUENCE")
	}
	job.AckSeq = seq
	if err := j.save(job); err != nil {
		return err
	}
	jobs[id] = job
	return nil
}

func recordName(id string) string {
	h := sha256.Sum256([]byte(id))
	return hex.EncodeToString(h[:]) + ".json"
}
func (j *journal) canAccept(jobs map[string]protocol.Job) bool {
	if len(j.sizes) >= maxJobs {
		return false
	}
	reserved := j.total + maxRecordBytes
	for id, job := range jobs {
		if !protocol.Terminal(job.State) {
			reserved += maxRecordBytes - j.sizes[id]
		}
	}
	return reserved <= maxJournalBytes
}
func (j *journal) save(job protocol.Job) error {
	if job.HistoryPruned {
		return fmt.Errorf("receipt is immutable")
	}
	data, err := json.Marshal(job)
	if err != nil {
		return err
	}
	if int64(len(data)) > maxRecordBytes || j.total-j.sizes[job.ID]+int64(len(data)) > maxJournalBytes {
		return fmt.Errorf("RESOURCE_LIMIT: journal capacity")
	}
	if err = atomicWrite(filepath.Join(j.dir, recordName(job.ID)), data, 0600); err != nil {
		return err
	}
	j.total += int64(len(data)) - j.sizes[job.ID]
	j.sizes[job.ID] = int64(len(data))
	return nil
}

func atomicWrite(path string, data []byte, mode os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tendril-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if err = f.Chmod(mode); err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = atomicRename(name, path); err != nil {
		return err
	}
	return syncDirectory(filepath.Dir(path))
}

func boundedRead(path string, limit int64) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("UNSUPPORTED_FILE_TYPE: bounded reads require a regular file")
	}
	f, err := openReadableFile(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err = f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("UNSUPPORTED_FILE_TYPE: bounded reads require a regular file")
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err == nil && int64(len(b)) > limit {
		return nil, fmt.Errorf("RESOURCE_LIMIT: file exceeds %d bytes", limit)
	}
	return b, err
}
