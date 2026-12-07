package protocol

import "testing"

func TestSupervisorHealthOnlyForwardsFixedVocabulary(t *testing.T) {
	h := &SupervisorHealth{State: "backoff", Reason: "heartbeat_stalled", Attempts: 3}
	s := SafeUpdaterStatus(&UpdaterStatus{State: "ready", Health: h})
	if s.Health == nil || s.Health == h || s.Health.Attempts != 3 {
		t.Fatal("health not safely copied")
	}
	h.State = "private path or output"
	if SafeUpdaterStatus(&UpdaterStatus{State: "ready", Health: h}).Health != nil {
		t.Fatal("arbitrary health text forwarded")
	}
	h.State = "backoff"
	h.Reason = "arbitrary error"
	if SafeSupervisorHealth(h) != nil {
		t.Fatal("arbitrary reason forwarded")
	}
}
