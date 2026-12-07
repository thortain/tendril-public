package main

import "testing"

// #154: the broker knows why it closed a session, and the attach loop must say
// so when the endpoint never did. These pin the three states that matter: a
// reason with no endpoint account (must be reported), an endpoint that already
// explained itself (must not be contradicted by a second line), and an ordinary
// close with no reason (must stay silent, or every clean exit looks like a
// finding).
func TestSessionEndNote(t *testing.T) {
	cases := []struct {
		name         string
		reason       string
		endpointSaid bool
		want         string
	}{
		{"device stream ended", "SESSION_LOST: device stream ended", false, "tendril: session ended without an account from the endpoint: SESSION_LOST: device stream ended"},
		{"idle bound passed", "SESSION_IDLE_TIMEOUT", false, "tendril: session ended without an account from the endpoint: SESSION_IDLE_TIMEOUT"},
		{"endpoint already said", "SESSION_LOST: device stream ended", true, ""},
		{"clean close", "", false, ""},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			if got := sessionEndNote(tc.reason, tc.endpointSaid); got != tc.want {
				t.Fatalf("note %q, want %q", got, tc.want)
			}
		})
	}
}
