package management

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"

	"github.com/thortain/tendril-public/internal/protocol"
)

type Discovery struct {
	EndpointConfig string `json:"endpoint_config"`
	DeviceID       string `json:"device_id"`
	Route          string `json:"route"`
	Broker         string `json:"broker"`
	ServerName     string `json:"server_name"`
	CAFingerprint  string `json:"ca_sha256"`
}

func Discover(path string) (Discovery, error) {
	c, err := ReadEndpoint(path)
	if err != nil {
		return Discovery{}, err
	}
	ca, err := readSmall(c.CAFile)
	if err != nil {
		return Discovery{}, err
	}
	p, _ := pem.Decode(ca)
	if p == nil || p.Type != "CERTIFICATE" {
		return Discovery{}, errors.New("invalid controller CA")
	}
	hash := sha256.Sum256(p.Bytes)
	return Discovery{EndpointConfig: path, DeviceID: c.DeviceID, Route: c.Route, Broker: c.Broker, ServerName: c.ServerName, CAFingerprint: hex.EncodeToString(hash[:])}, nil
}
func readSmall(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > 64<<10 {
		return nil, errors.New("invalid credential file")
	}
	b := make([]byte, st.Size())
	_, err = f.ReadAt(b, 0)
	return b, err
}

// Pair is resumable: save the new private key/CSR before the network request,
// reuse them on retry, and let the controller return the same durable identity.
// It does not alter the endpoint, its enrollment or any OS service.
func Pair(ctx context.Context, endpointConfig, state string) (Connection, error) {
	c, err := ReadEndpoint(endpointConfig)
	if err != nil {
		return Connection{}, err
	}
	connection := Connection{Broker: c.Broker, ServerName: c.ServerName, StateDir: state}
	ca, err := readSmall(c.CAFile)
	if err != nil {
		return connection, err
	}
	s, err := OpenStore(state, true)
	if err != nil {
		return connection, err
	}
	defer s.Close()
	var id Identity
	b, err := s.Read("identity.json")
	if err == nil {
		if err = json.Unmarshal(b, &id); err != nil {
			return connection, errors.New("invalid saved management identity; no replacement attempted")
		}
		if id.Broker != c.Broker || id.ServerName != c.ServerName || id.DeviceID != c.DeviceID || id.Route != c.Route || !bytes.Equal(id.CA, ca) {
			return connection, errors.New("saved management identity belongs to a different endpoint or controller")
		}
		if id.ID != "" {
			// Healthy repeat setup does not need endpoint private-key access.
			conn, _, e := Connect(connection)
			if e == nil {
				reply, renewErr := protocol.RenewManagement(ctx, conn)
				conn.Close()
				if renewErr == nil {
					return connection, SaveCertificate(connection, id, reply)
				}
			}
		}
	} else if !os.IsNotExist(err) {
		return connection, err
	} else {
		_, key, e := ed25519.GenerateKey(rand.Reader)
		if e != nil {
			return connection, e
		}
		der, e := x509.MarshalPKCS8PrivateKey(key)
		if e != nil {
			return connection, e
		}
		csr, e := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: "management"}}, key)
		if e != nil {
			return connection, e
		}
		id = Identity{Broker: c.Broker, ServerName: c.ServerName, DeviceID: c.DeviceID, Route: c.Route, CA: ca, Key: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), CSR: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csr})}
		b, _ = json.MarshalIndent(id, "", "  ")
		if e = s.Write("identity.json", b, true); e != nil {
			return connection, e
		}
	}
	certPEM, err := readSmall(c.CertFile)
	if err != nil {
		return connection, err
	}
	keyPEM, err := readSmall(c.KeyFile)
	if err != nil {
		return connection, err
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return connection, errors.New("invalid endpoint identity")
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return connection, err
	}
	if leaf.Subject.CommonName != c.DeviceID || len(leaf.Subject.OrganizationalUnit) != 1 || leaf.Subject.OrganizationalUnit[0] != c.Route {
		return connection, errors.New("endpoint configuration does not match its identity")
	}
	conn, err := Dial(c.Broker, c.ServerName, ca, cert)
	if err != nil {
		return connection, err
	}
	defer conn.Close()
	reply, err := protocol.PairManagement(ctx, conn, protocol.ManagementPairRequest{CSR: id.CSR})
	if err != nil {
		return connection, err
	}
	// Reauthorization can mint a new identity only during explicit Pair.
	id.ID = ""
	if err = SaveCertificate(connection, id, reply); err != nil {
		return connection, err
	}
	return connection, nil
}
func WriteClientConfig(c Connection) (string, error) {
	s, err := OpenStore(c.StateDir, false)
	if err != nil {
		return "", err
	}
	defer s.Close()
	b, _ := json.MarshalIndent(struct {
		Management Connection `json:"management"`
	}{c}, "", "  ")
	if old, e := s.Read("client.json"); e == nil && !bytes.Equal(old, b) {
		return "", errors.New("different client config already exists")
	} else if e != nil && !os.IsNotExist(e) {
		return "", e
	}
	if err = s.Write("client.json", b, false); err != nil {
		return "", err
	}
	return filepath.Join(c.StateDir, "client.json"), nil
}
