package management

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/thortain/tendril-public/internal/protocol"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

type Connection struct {
	Broker     string `json:"broker"`
	ServerName string `json:"server_name"`
	StateDir   string `json:"state_dir"`
}
type Identity struct {
	ID          string `json:"id"`
	Broker      string `json:"broker"`
	ServerName  string `json:"server_name"`
	DeviceID    string `json:"device_id"`
	Route       string `json:"route"`
	CA          []byte `json:"ca"`
	Key         []byte `json:"key"`
	CSR         []byte `json:"csr"`
	Certificate []byte `json:"certificate,omitempty"`
}

func PrivateDial(ctx context.Context, address string) (net.Conn, error) {
	return privateDial(ctx, address, net.DefaultResolver.LookupIPAddr, (&net.Dialer{}).DialContext)
}

// Resolve and validate the complete answer before dialing. IPv6 link-local
// addresses are unusable for this transport and are ignored, but every other
// disallowed address still rejects the answer rather than weakening the
// private-network boundary for mixed public/private DNS results.
func privateDial(ctx context.Context, address string, lookup func(context.Context, string) ([]net.IPAddr, error), dial func(context.Context, string, string) (net.Conn, error)) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	ips, err := lookup(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, errors.New("controller address has no IPs")
	}
	allowed := make([]net.IPAddr, 0, len(ips))
	for _, a := range ips {
		if a.IP.To4() == nil && a.IP.IsLinkLocalUnicast() {
			continue
		}
		if !a.IP.IsLoopback() && (a.IP.To4() == nil || !a.IP.IsPrivate()) {
			return nil, fmt.Errorf("CONTROLLER_ADDRESS_REJECTED: controller resolved to disallowed address %s; only private IPv4 or loopback addresses are permitted", a.String())
		}
		allowed = append(allowed, a)
	}
	if len(allowed) == 0 {
		return nil, errors.New("CONTROLLER_LINKLOCAL_ONLY: controller resolved only to IPv6 link-local addresses; configure a private IPv4 or loopback address")
	}
	for _, a := range allowed {
		var c net.Conn
		c, err = dial(ctx, "tcp", net.JoinHostPort(a.IP.String(), port))
		if err == nil {
			return c, nil
		}
	}
	return nil, err
}
func Dial(broker, serverName string, ca []byte, cert tls.Certificate) (*grpc.ClientConn, error) {
	if _, _, err := net.SplitHostPort(broker); err != nil || serverName == "" {
		return nil, errors.New("controller address and TLS name required")
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return nil, errors.New("invalid controller CA")
	}
	t := &tls.Config{RootCAs: pool, ServerName: serverName, Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}
	return grpc.NewClient("passthrough:///"+broker, grpc.WithTransportCredentials(credentials.NewTLS(t)), grpc.WithContextDialer(PrivateDial), grpc.WithNoProxy(), grpc.WithDisableRetry())
}
func Load(c Connection) (Identity, error) {
	s, err := OpenStore(c.StateDir, false)
	if err != nil {
		return Identity{}, err
	}
	defer s.Close()
	b, err := s.Read("identity.json")
	if err != nil {
		return Identity{}, err
	}
	var id Identity
	if err = json.Unmarshal(b, &id); err != nil {
		return Identity{}, errors.New("invalid management identity state")
	}
	if id.Broker != c.Broker || id.ServerName != c.ServerName || id.ID == "" {
		return Identity{}, errors.New("management configuration does not match its paired identity")
	}
	return id, nil
}
func SaveCertificate(c Connection, id Identity, reply protocol.ManagementIdentity) error {
	cert, err := tls.X509KeyPair(reply.Certificate, id.Key)
	if err != nil {
		return errors.New("management certificate does not match the private key")
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return err
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(id.CA)
	if _, err = leaf.Verify(x509.VerifyOptions{Roots: pool, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		return errors.New("management certificate does not match controller trust")
	}
	if reply.ID == "" || (id.ID != "" && reply.ID != id.ID) || leaf.Subject.CommonName != reply.ID || len(leaf.Subject.OrganizationalUnit) != 1 || leaf.Subject.OrganizationalUnit[0] != "management" {
		return errors.New("invalid management certificate identity")
	}
	id.ID = reply.ID
	id.Certificate = reply.Certificate
	s, err := OpenStore(c.StateDir, false)
	if err != nil {
		return err
	}
	defer s.Close()
	b, _ := json.MarshalIndent(id, "", "  ")
	return s.Write("identity.json", b, false)
}
func Connect(c Connection) (*grpc.ClientConn, Identity, error) {
	id, err := Load(c)
	if err != nil {
		return nil, id, err
	}
	cert, err := tls.X509KeyPair(id.Certificate, id.Key)
	if err != nil {
		return nil, id, errors.New("invalid management credentials")
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return nil, id, err
	}
	if !time.Now().Before(leaf.NotAfter) {
		return nil, id, errors.New("MANAGEMENT_CERTIFICATE_EXPIRED: repeat authorized setup")
	}
	conn, err := Dial(c.Broker, c.ServerName, id.CA, cert)
	return conn, id, err
}

// ReadEndpoint returns structured configuration only to the local caller. Never
// serialize it for discovery output: it may contain private operational fields.
func ReadEndpoint(path string) (protocol.Config, error) {
	var c protocol.Config
	if !filepath.IsAbs(path) {
		return c, errors.New("absolute endpoint configuration required")
	}
	if err := localPath(path); err != nil {
		return c, err
	}
	f, err := os.Open(path)
	if err != nil {
		return c, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > 64<<10 {
		return c, errors.New("invalid endpoint configuration")
	}
	if err = json.NewDecoder(f).Decode(&c); err != nil {
		return c, errors.New("invalid endpoint configuration JSON")
	}
	if c.DeviceID == "" || c.Route == "" || c.Broker == "" || c.ServerName == "" {
		return c, errors.New("endpoint is not enrolled")
	}
	for _, p := range []string{c.CAFile, c.CertFile, c.KeyFile} {
		if !filepath.IsAbs(p) {
			return c, errors.New("absolute endpoint credential paths required")
		}
		if err := localPath(p); err != nil {
			return c, err
		}
	}
	return c, nil
}
