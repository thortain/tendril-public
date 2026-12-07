// tendril-enroll-csr signs an endpoint-generated public CSR using an enrollment
// authorization that remains on the operator's host. Its output is public.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"flag"
	"fmt"
	"github.com/thortain/tendril-public/internal/buildinfo"
	"github.com/thortain/tendril-public/internal/protocol"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"os"
	"strings"
	"time"
)

func run() error {
	address := flag.String("broker", "", "private broker address")
	name := flag.String("server-name", "", "pinned TLS DNS name")
	caPath := flag.String("ca", "", "trusted CA file")
	csrPath := flag.String("csr", "", "public CSR file")
	ticketPath := flag.String("ticket", "", "protected enrollment JSON file")
	out := flag.String("out", "", "public certificate reply JSON path")
	flag.Parse()
	ca, e := os.ReadFile(*caPath)
	if e != nil {
		return e
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return fmt.Errorf("invalid CA")
	}
	csr, e := os.ReadFile(*csrPath)
	if e != nil {
		return e
	}
	b, e := os.ReadFile(*ticketPath)
	if e != nil {
		return e
	}
	var ticket struct {
		Token string `json:"token"`
	}
	if e = json.Unmarshal(b, &ticket); e != nil {
		return e
	}
	conn, e := grpc.NewClient(*address, grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{RootCAs: pool, ServerName: *name, MinVersion: tls.VersionTLS13})))
	if e != nil {
		return e
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	reply, e := protocol.Enroll(ctx, conn, protocol.Enrollment{Token: strings.TrimSpace(ticket.Token), CSR: csr})
	if e != nil {
		return e
	}
	b, e = json.MarshalIndent(reply, "", "  ")
	if e != nil {
		return e
	}
	return os.WriteFile(*out, b, 0600)
}
func main() {
	if buildinfo.Handle(protocol.BuildVersion) {
		return
	}
	if e := run(); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
