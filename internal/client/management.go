package client

import (
	"bytes"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/thortain/tendril-public/internal/management"
	"github.com/thortain/tendril-public/internal/protocol"
)

// Each request owns its TLS channel so credential renewal cannot close a
// concurrent mutation's transport. No automatic application-level retry occurs.
type managementTransport struct{ config management.Connection }

func (t *managementTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" || r.URL.Host != "127.0.0.1" || r.Header.Get("Origin") != "" {
		return nil, errors.New("invalid native management API request")
	}
	var body []byte
	if r.Body != nil {
		defer r.Body.Close()
		var err error
		body, err = io.ReadAll(io.LimitReader(r.Body, protocol.ManagementBodyBytes+1))
		if err != nil {
			return nil, err
		}
	}
	if len(body) > protocol.ManagementBodyBytes {
		return nil, errors.New("API body exceeds 2 MiB; use file transfers")
	}
	conn, id, err := management.Connect(t.config)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	p, _ := pem.Decode(id.Certificate)
	if p == nil {
		return nil, errors.New("invalid management certificate")
	}
	cert, err := x509.ParseCertificate(p.Bytes)
	if err != nil {
		return nil, err
	}
	if time.Until(cert.NotAfter) < 30*24*time.Hour {
		reply, e := protocol.RenewManagement(r.Context(), conn)
		if e != nil {
			return nil, e
		}
		if err = management.SaveCertificate(t.config, id, reply); err != nil {
			return nil, err
		}
	}
	result, err := protocol.CallManagement(r.Context(), conn, protocol.ManagementRequest{Method: r.Method, Path: r.URL.RequestURI(), Body: body})
	if err != nil {
		return nil, err
	}
	if result.Status < 100 || result.Status > 599 || len(result.Body) > protocol.ManagementBodyBytes {
		return nil, errors.New("invalid management API response")
	}
	head := make(http.Header)
	head.Set("Content-Type", result.ContentType)
	return &http.Response{StatusCode: result.Status, Status: strconv.Itoa(result.Status) + " " + http.StatusText(result.Status), Header: head, Body: io.NopCloser(bytes.NewReader(result.Body)), ContentLength: int64(len(result.Body)), Request: r}, nil
}
