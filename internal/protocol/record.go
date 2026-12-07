package protocol

import (
	"encoding/json"
	"fmt"
)

const MaxRecordJSON = 1536 * 1024
const MaxErrorText = 8192

// ValidateRecord limits a snapshot supplied by an authenticated endpoint before
// it can consume broker storage. Binding and sequence ordering are checked by
// the broker against its own durable request separately.
func ValidateRecord(j Job) error {
	if j.HistoryPruned {
		if err := ValidateResultReceipt(j); err != nil {
			return err
		}
	} else if j.ResultDigest != "" {
		return fmt.Errorf("UNEXPECTED_RESULT_DIGEST")
	}
	if j.Seq == 0 {
		return fmt.Errorf("INVALID_RECORD_SEQUENCE")
	}
	if j.State != "accepted" && j.State != "starting" && j.State != "running" && !Terminal(j.State) {
		return fmt.Errorf("INVALID_RECORD_STATE")
	}
	if len(j.Result.Stdout)+len(j.Result.Stderr) > MaxOutput || len(j.Result.Content) > MaxContent || len(j.Result.Entries) > 256 {
		return fmt.Errorf("RESOURCE_LIMIT: record output")
	}
	if len(j.Result.Error) > MaxErrorText || len(j.Result.Termination) > 4096 || len(j.Result.Encoding) > 128 || len(j.Result.SHA256) > 64 {
		return fmt.Errorf("RESOURCE_LIMIT: record result metadata")
	}
	for _, entry := range j.Result.Entries {
		if len(entry.Name) > 1024 || entry.Size < 0 {
			return fmt.Errorf("INVALID_FILE_ENTRY")
		}
	}
	for _, field := range []string{j.Identity.Account, j.Identity.UID, j.Identity.OS, j.Identity.Arch, j.Identity.Hostname, j.Identity.Home, j.Identity.Supervision} {
		if len(field) > 4096 {
			return fmt.Errorf("RESOURCE_LIMIT: record identity")
		}
	}
	data, err := json.Marshal(j)
	if err != nil {
		return err
	}
	if len(data) > MaxRecordJSON {
		return fmt.Errorf("RESOURCE_LIMIT: serialized record")
	}
	return nil
}
