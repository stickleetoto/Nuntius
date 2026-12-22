package osservice

import (
	"io"
	"os"
	"path/filepath"
	"sync"
)

// maxLogSize bounds the log and the one older copy of it.
const maxLogSize = 1 << 20

// serviceLog is the output of a service whose manager keeps no log. It starts
// over when the file gets too large.
type serviceLog struct {
	sync.Mutex
	path string
	file *os.File
	max  int64
}

// openLog returns nil when there is no place for a log.
func openLog(role string) *serviceLog {
	home := os.Getenv("NUNTIUS_HOME")
	if home == "" {
		return nil
	}
	path := filepath.Join(home, "logs", "nuntius-"+role+".log")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil
	}
	return &serviceLog{path: path, file: file, max: maxLogSize}
}

func (l *serviceLog) Write(p []byte) (int, error) {
	l.Lock()
	defer l.Unlock()
	if info, err := l.file.Stat(); err == nil && info.Size() > 0 && info.Size()+int64(len(p)) > l.max {
		// A failed rotation must not stop the service or lose this line.
		_ = l.rotate()
	}
	return l.file.Write(p)
}

// rotate empties the file instead of replacing it, because launchd keeps the
// same file open for the output of a crash.
func (l *serviceLog) rotate() error {
	from, err := os.Open(l.path)
	if err != nil {
		return err
	}
	defer from.Close()
	to, err := os.OpenFile(l.path+".old", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(to, from)
	if closeErr := to.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Truncate(l.path, 0)
}

func (l *serviceLog) Close() error { return l.file.Close() }
