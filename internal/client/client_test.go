package client

import (
	"context"
	"github.com/thortain/tendril-public/internal/protocol"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestWaitRetainsRecoveryHandleOnBrokerFailure(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "unavailable", 503) }))
	defer s.Close()
	c := &Client{URL: s.URL, HTTP: s.Client()}
	original := protocol.Job{ID: "known-job", State: "running", Request: protocol.Request{RequestID: "intended-once"}}
	j, e := c.Wait(context.Background(), original, time.Second)
	if e == nil || j.ID != original.ID || j.Request.RequestID != original.Request.RequestID {
		t.Fatal("transient broker failure discarded durable recovery identity")
	}
}
