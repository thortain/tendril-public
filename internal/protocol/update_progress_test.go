package protocol

import "testing"

func TestUpdaterProgressCannotInjectStagesOrInvalidByteCounts(t *testing.T) {
	for _, p := range []UpdateProgress{{Stage: "raw private error"}, {Stage: "downloading", BytesTotal: 10, BytesDone: 11}, {Stage: "downloading", BytesTotal: 10, BytesDone: -1}, {Stage: "downloading", BytesTotal: 257 << 20}, {Stage: "downloading"}} {
		s := SafeUpdaterStatus(&UpdaterStatus{State: "checking", Progress: &p})
		if s == nil || s.Progress != nil {
			t.Fatalf("unsafe progress retained: %+v", s)
		}
	}
	p := UpdateProgress{Stage: "downloading", BytesDone: 4, BytesTotal: 10}
	s := SafeUpdaterStatus(&UpdaterStatus{State: "checking", Progress: &p})
	if s.Progress == nil || s.Progress.BytesDone != 4 {
		t.Fatal("valid measured progress lost")
	}
	p.BytesDone = 9
	if s.Progress.BytesDone != 4 {
		t.Fatal("status aliases mutable caller memory")
	}
	if SafeUpdaterStatus(&UpdaterStatus{State: "ready", Result: "failed", Progress: &p}).Progress != nil {
		t.Fatal("finished status retained unfinished progress")
	}
}
