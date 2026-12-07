package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/thortain/tendril-public/internal/protocol"
)

// TestListTransfersIsATransport pins that the client sends what the operator
// asked for and nothing else: unsupplied filters are absent (so broker defaults
// apply), a zero limit is not sent as page size zero, values survive escaping,
// and a broker refusal arrives verbatim rather than being re-worded locally.
func TestListTransfersIsATransport(t *testing.T) {
	var lastQuery string
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		lastQuery = r.URL.RawQuery
		if r.URL.Path != "/v1/transfers" {
			t.Errorf("path %s", r.URL.Path)
		}
		if strings.Contains(r.URL.RawQuery, "attantion") {
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":"unknown transfer state"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(protocol.TransferList{
			Transfers: []protocol.Transfer{{ID: "tr-1", State: "staged", DeviceID: r.URL.Query().Get("device_id")}},
			Total:     1, Offset: 0, Limit: 50,
			Counts: protocol.TransferCounts{Total: 1, Active: 1},
		})
	}))
	defer srv.Close()

	c := &Client{URL: srv.URL, Token: "lab-token", HTTP: srv.Client()}

	got, e := c.ListTransfers(context.Background(), TransferListFilter{})
	if e != nil {
		t.Fatalf("unfiltered: %v", e)
	}
	if lastQuery != "" {
		t.Fatalf("empty filter sent parameters anyway: %q", lastQuery)
	}
	if got.Total != 1 || got.Counts.Total != 1 {
		t.Fatalf("envelope decode: %+v", got)
	}

	if _, e = c.ListTransfers(context.Background(), TransferListFilter{DeviceID: "dev & a", Route: "lab", Direction: "download", State: "attention", Limit: 7, Offset: 3}); e != nil {
		t.Fatalf("filtered: %v", e)
	}
	for _, want := range []string{"device_id=dev+%26+a", "route=lab", "direction=download", "state=attention", "limit=7", "offset=3"} {
		if !strings.Contains(lastQuery, want) {
			t.Fatalf("query %q lost %q", lastQuery, want)
		}
	}

	if _, e = c.ListTransfers(context.Background(), TransferListFilter{State: "staged"}); e != nil {
		t.Fatalf("staged: %v", e)
	}
	if strings.Contains(lastQuery, "limit") {
		t.Fatalf("zero limit must not be sent as page size zero: %q", lastQuery)
	}

	_, e = c.ListTransfers(context.Background(), TransferListFilter{State: "attantion"})
	if e == nil || !strings.Contains(e.Error(), "broker 400") || !strings.Contains(e.Error(), "unknown transfer state") {
		t.Fatalf("broker refusal was not surfaced verbatim: %v", e)
	}
	if hits != 4 {
		t.Fatalf("expected four requests, saw %d: an assertion above never reached the server", hits)
	}
}
