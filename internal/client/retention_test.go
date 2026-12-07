package client

import (
	"errors"
	"strings"
	"testing"

	"github.com/thortain/tendril-public/internal/protocol"
)

func TestMCPDistinguishesRejectedSubmissionFromAmbiguousTransport(t *testing.T) {
	r := protocol.Request{RequestID: "retained-request"}
	for _, test := range []struct {
		err      error
		admitted bool
		want     string
	}{
		{&HTTPError{Status: 409, Body: "RESOURCE_LIMIT: protected job count"}, false, "broker refused submission"},
		{errors.New("connection closed"), false, "recover this request"},
		{&HTTPError{Status: 404, Body: "lookup unavailable"}, true, "recover this request"},
	} {
		j := protocol.Job{}
		if test.admitted {
			j.ID = "durable-job"
			j.State = "running"
		}
		result, v, err := jobResult(j, r, 0, test.err)
		if err != nil || !result.IsError || v.RequestID != r.RequestID || v.JobID != j.ID || !strings.Contains(v.Error, test.want) {
			t.Fatalf("lost refusal/recovery distinction: %+v %v", v, err)
		}
	}
}

func TestMCPCompactedSuccessIsNotEmptySuccessfulOutput(t *testing.T) {
	j := protocol.Job{ID: "original", State: "succeeded", HistoryPruned: true, Request: protocol.Request{RequestID: "once"}, Result: protocol.Result{Truncated: true, Error: "RESULT_PRUNED"}}
	result, v, err := jobResult(j, j.Request, 0, nil)
	if err != nil || !result.IsError || !v.HistoryPruned || v.State != "succeeded" || v.JobID != "original" || !v.Truncated || v.Error != "RESULT_PRUNED" {
		t.Fatalf("pruned result misrepresented: %+v %v", v, err)
	}
}
