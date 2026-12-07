package main

import (
	"strings"
	"testing"

	"github.com/thortain/tendril-public/internal/protocol"
)

// TestResolveRequestID pins the recovery lookup's failure modes. Guessing when
// the store returns something unexpected would point an operator at a different
// operation than the one they asked about.
func TestResolveRequestID(t *testing.T) {
	one := protocol.JobList{Jobs: []protocol.JobSummary{{ID: "job-1", RequestID: "req-1"}}}
	id, e := resolveRequestID("req-1", one)
	if e != nil || id != "job-1" {
		t.Fatalf("single match: %q %v", id, e)
	}

	_, e = resolveRequestID("req-missing", protocol.JobList{})
	if e == nil {
		t.Fatal("a miss was reported as success")
	}
	msg := strings.ToLower(e.Error())
	for _, want := range []string{"never submitted", "retention"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("miss message should name both explanations, missing %q: %s", want, e)
		}
	}

	many := protocol.JobList{Jobs: []protocol.JobSummary{{ID: "job-a", RequestID: "req-dup"}, {ID: "job-b", RequestID: "req-dup"}}}
	_, e = resolveRequestID("req-dup", many)
	if e == nil {
		t.Fatal("multiple matches were accepted")
	}
	for _, want := range []string{"job-a", "job-b", "unique", "-id"} {
		if !strings.Contains(e.Error(), want) {
			t.Fatalf("ambiguity message lost %q: %s", want, e)
		}
	}
	if strings.Contains(e.Error(), "newest") {
		t.Fatalf("ambiguity message must not suggest a pick: %s", e)
	}
}
