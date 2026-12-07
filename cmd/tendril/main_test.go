package main

import (
	"bytes"
	"strings"
	"testing"
)

// TestReportShedAnnouncesOnlyNewLoss covers the rule the terminal path depends
// on: the broker counter is cumulative, so the CLI must announce the increase
// once and stay quiet while it repeats the same total. Reporting the total on
// every poll would make one shed look like fresh loss forever, and silence when
// the counter rises is the failure this whole path exists to prevent.
func TestReportShedAnnouncesOnlyNewLoss(t *testing.T) {
	cases := []struct {
		name     string
		reported int64
		dropped  int64
		want     string
		wantMark int64
	}{
		{"first discards are announced", 0, 44, "tendril: 44 output frame(s) shed by the broker; the transcript is incomplete\n", 44},
		{"the same total is not announced again", 44, 44, "", 44},
		{"a later poll announces only the increase", 44, 60, "tendril: 16 output frame(s) shed by the broker; the transcript is incomplete\n", 60},
		{"nothing is announced when nothing was shed", 0, 0, "", 0},
		{"a counter that cannot go backwards is ignored", 60, 12, "", 60},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			got := reportShed(&buf, tc.reported, tc.dropped)
			if buf.String() != tc.want {
				t.Fatalf("announced %q, want %q", buf.String(), tc.want)
			}
			if got != tc.wantMark {
				t.Fatalf("high-water mark %d, want %d", got, tc.wantMark)
			}
			if tc.want != "" {
				for _, needle := range []string{"shed by the broker", "incomplete"} {
					if !strings.Contains(buf.String(), needle) {
						t.Fatalf("the announcement lost %q: %s", needle, buf.String())
					}
				}
			}
		})
	}
}
