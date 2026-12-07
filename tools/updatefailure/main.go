// updatefailure is a disposable signed-update drill fixture, never an endpoint.
// It reports real build provenance, then fails when a supervisor tries to run it.
package main

import (
	"github.com/thortain/tendril-public/internal/buildinfo"
	"github.com/thortain/tendril-public/internal/protocol"
	"os"
)

func main() {
	if buildinfo.Handle(protocol.BuildVersion) {
		return
	}
	os.Exit(42)
}
