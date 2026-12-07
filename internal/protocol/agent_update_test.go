package protocol

import "testing"

func TestAgentUpdateRequiresExecAndRejectsCommandOrQueue(t *testing.T) {
	r := Request{Version: Version, RequestID: "request", DeviceID: "device", Route: "native", Profile: "operator", Operation: "agent.update", TimeoutMS: 1000}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	if !CapabilityAllowed([]string{"exec"}, r.Operation) || CapabilityAllowed([]string{"files.read"}, r.Operation) {
		t.Fatal("update must require existing exec grant")
	}
	for _, mutate := range []func(*Request){func(r *Request) { r.Executable = "arbitrary" }, func(r *Request) { r.Path = "feed" }, func(r *Request) { r.QueueIfOffline = true }, func(r *Request) { r.Args = []string{"x"} }} {
		x := r
		mutate(&x)
		if x.Validate() == nil {
			t.Fatalf("accepted forbidden update fields: %+v", x)
		}
	}
}
