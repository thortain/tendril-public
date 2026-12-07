package protocol

import (
	"math"
	"testing"
)

func TestTransferSizeUsesNonnegative64BitRange(t *testing.T) {
	tx := Transfer{RequestID: "fixture", DeviceID: "device", Route: "native", Profile: "operator", Direction: "upload", Path: "/fixture", WriteMode: "create"}
	for _, size := range []int64{0, 4 << 30, 5 << 30, math.MaxInt64} {
		tx.Size = size
		if err := tx.Validate(); err != nil {
			t.Fatalf("size %d: %v", size, err)
		}
	}
	tx.Size = -1
	if tx.Validate() == nil {
		t.Fatal("negative transfer size accepted")
	}
}
