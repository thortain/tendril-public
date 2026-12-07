package autoupdate

import (
	"errors"
	"io"
	"os"
	"sync"
)

// endpointLog bounds the live child log as it is written, not merely at the
// next supervisor restart. A full log is truncated before the next write.
type endpointLog struct {
	mu          sync.Mutex
	f           *os.File
	size, limit int64
}

func openEndpointLog(path string, limit int64) (*endpointLog, error) {
	if limit <= 0 {
		return nil, errors.New("invalid log limit")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if info.Size() > limit {
		if err = f.Truncate(0); err != nil {
			f.Close()
			return nil, err
		}
	}
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		f.Close()
		return nil, err
	}
	return &endpointLog{f: f, size: size, limit: limit}, nil
}

func (l *endpointLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	original := len(p)
	if int64(len(p)) > l.limit {
		p = p[int64(len(p))-l.limit:]
	}
	if l.size+int64(len(p)) > l.limit {
		if err := l.f.Truncate(0); err != nil {
			return 0, err
		}
		if _, err := l.f.Seek(0, io.SeekStart); err != nil {
			return 0, err
		}
		l.size = 0
	}
	n, err := l.f.Write(p)
	l.size += int64(n)
	if err != nil {
		return n, err
	}
	if n != len(p) {
		return n, io.ErrShortWrite
	}
	return original, nil
}

func (l *endpointLog) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.f.Close()
}
