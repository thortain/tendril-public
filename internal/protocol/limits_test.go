package protocol

import (
	"strings"
	"testing"
)

func TestPrivatePrefixMustExcludeEveryPublicAddress(t *testing.T) {
	for _, value := range []string{"10.0.0.0/8", "10.20.30.0/24", "172.16.0.0/12", "192.168.0.0/16", "127.0.0.0/8", "127.0.0.1/32", "::1/128"} {
		if _, err := ParsePrivateCIDR(value); err != nil {
			t.Errorf("private prefix %s rejected: %v", value, err)
		}
	}
	for _, value := range []string{"10.0.0.0/7", "192.168.0.0/13", "172.0.0.0/12", "126.0.0.0/7", "0.0.0.0/0", "11.0.0.0/8", "::/0", "fc00::/7"} {
		if _, err := ParsePrivateCIDR(value); err == nil {
			t.Errorf("prefix %s reaches unsupported address space", value)
		}
	}
}

func TestEndpointRecordRejectsInvalidStateAndStorageOverflow(t *testing.T) {
	valid := Job{State: "succeeded", Seq: 1, Result: Result{Stdout: []byte("fixture"), Encoding: "raw-bytes"}}
	if err := ValidateRecord(valid); err != nil {
		t.Fatal(err)
	}
	invalid := valid
	invalid.State = "queued"
	if ValidateRecord(invalid) == nil {
		t.Fatal("endpoint could reset job to broker queue state")
	}
	invalid = valid
	invalid.Seq = 0
	if ValidateRecord(invalid) == nil {
		t.Fatal("zero endpoint sequence accepted")
	}
	invalid = valid
	invalid.Result.Stdout = make([]byte, MaxOutput)
	invalid.Result.Stderr = []byte("over")
	if ValidateRecord(invalid) == nil {
		t.Fatal("combined output cap not enforced")
	}
	invalid = valid
	invalid.Result.Error = strings.Repeat("x", MaxErrorText+1)
	if ValidateRecord(invalid) == nil {
		t.Fatal("unbounded error persisted")
	}
	invalid = valid
	invalid.Request.Args = []string{strings.Repeat("x", MaxRecordJSON)}
	if ValidateRecord(invalid) == nil {
		t.Fatal("oversized serialized record accepted")
	}
}
