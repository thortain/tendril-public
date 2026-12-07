package protocol

import (
	"strings"
	"testing"
)

func TestNotificationRequestBoundsAndAuthority(t *testing.T) {
	r := Request{Version: Version, RequestID: "r", DeviceID: "d", Route: "native", Profile: "operator", Operation: "notification.send", NotificationSession: strings.Repeat("a", 32), NotificationTitle: "Notice", NotificationMessage: "Hello\nworld", TimeoutMS: 30000}
	if e := r.Validate(); e != nil {
		t.Fatal(e)
	}
	if !CapabilityAllowed([]string{"exec"}, r.Operation) || CapabilityAllowed([]string{"files.read"}, r.Operation) {
		t.Fatal("notification did not require exec")
	}
	cases := []func(*Request){func(x *Request) { x.NotificationSession = "" }, func(x *Request) { x.NotificationTitle = "  " }, func(x *Request) { x.NotificationTitle = strings.Repeat("😀", 31) }, func(x *Request) { x.NotificationMessage = strings.Repeat("a", 241) }, func(x *Request) { x.NotificationTitle = "bad\nline" }, func(x *Request) { x.NotificationMessage = "bad\x00text" }, func(x *Request) { x.QueueIfOffline = true }, func(x *Request) { x.Executable = "arbitrary" }}
	for i, change := range cases {
		x := r
		change(&x)
		if x.Validate() == nil {
			t.Fatalf("case %d accepted", i)
		}
	}
}
func TestNotificationRejectsTimeoutBeyondAdmissionWindow(t *testing.T) {
	r := Request{Version: Version, RequestID: "r", DeviceID: "d", Route: "native", Profile: "operator", Operation: "notification.send", NotificationSession: strings.Repeat("a", 32), NotificationTitle: "Title", NotificationMessage: "Body", TimeoutMS: 30001}
	if r.Validate() == nil {
		t.Fatal("notification timeout exceeds admission window")
	}
}
