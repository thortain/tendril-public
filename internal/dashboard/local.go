package dashboard

import (
	"io/fs"
	"net/http"
)

// NewLocal uses the same owner-authenticated launcher and browser protections
// as the controller, but has no operator credential or command execution API.
func NewLocal(address string, status func() any) (*Server, error) {
	s, err := New(nil, address)
	if err != nil {
		return nil, err
	}
	web, err := fs.Sub(assets, "local")
	if err != nil {
		return nil, err
	}
	s.localStatus = status
	s.files = http.FileServer(http.FS(web))
	return s, nil
}
