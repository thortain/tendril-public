package protocol

import (
	"encoding/hex"
	"fmt"
	"reflect"
)

// RecordDigest is stable across broker bookkeeping and endpoint acknowledgments.
func RecordDigest(j Job) string { return Digest([]any{j.State, j.Identity, j.Result}) }

// ResultReceipt retains the original request binding and terminal metadata.
// It never changes the record sequence or renews its retention timestamp.
func ResultReceipt(j Job) Job {
	if !j.HistoryPruned {
		j.ResultDigest = RecordDigest(j)
	}
	j.HistoryPruned = true
	j.Result = Result{ExitCode: j.Result.ExitCode, Encoding: j.Result.Encoding,
		Termination: j.Result.Termination, SHA256: j.Result.SHA256, Size: j.Result.Size,
		Truncated: true, Error: "RESULT_PRUNED: retained outcome and request identity only; full request and output reclaimed under storage pressure; do not re-execute"}
	return j
}

// ValidateResultReceipt validates the compact form, not execution authority.
// Callers still bind the original request digest, target and authenticated route.
func ValidateResultReceipt(j Job) error {
	b, err := hex.DecodeString(j.ResultDigest)
	if !j.HistoryPruned || !Terminal(j.State) || j.State == "outcome_unknown" || j.RecoveryPending || j.Seq == 0 || len(b) != 32 || err != nil || j.ResultDigest != hex.EncodeToString(b) || !reflect.DeepEqual(j.Result, ResultReceipt(j).Result) {
		return fmt.Errorf("INVALID_RESULT_RECEIPT")
	}
	return nil
}
