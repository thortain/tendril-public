package protocol

import "testing"

func TestExpectedSHA256Validation(t *testing.T) {
	base := Request{Version: Version, RequestID: "r", DeviceID: "d", Route: "native", Profile: "operator", Operation: "files.write", Path: "/x", WriteMode: "replace", Content: []byte("c"), TimeoutMS: 1000}
	good := "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	base.ExpectedSHA256 = good
	if err := base.Validate(); err != nil {
		t.Fatalf("valid precondition rejected: %v", err)
	}
	base.WriteMode = "create"
	if err := base.Validate(); err == nil {
		t.Fatal("expected_sha256 accepted with create mode")
	}
	base.WriteMode = "replace"
	base.ExpectedSHA256 = good + "0"
	if err := base.Validate(); err == nil {
		t.Fatal("over-long digest accepted")
	}
	base.ExpectedSHA256 = "ZZ" + good[2:]
	if err := base.Validate(); err == nil {
		t.Fatal("non-hex digest accepted")
	}
}
