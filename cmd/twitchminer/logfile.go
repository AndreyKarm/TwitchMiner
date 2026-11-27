package main

import (
	"os"
	"sync"
)

// maxLogSize is how large the log grows before it's moved to a .1 file and
// started fresh. One old log is kept.
const maxLogSize = 5 << 20

// logFile appends to the log, rotating it once it passes maxLogSize, also
// while the app runs: a tray app can run for weeks.
type logFile struct {
	path string
	max  int64

	mu   sync.Mutex
	f    *os.File
	size int64
}

// openLogFile opens the log for appending, rotating it first if it's
// already too big. It returns nil if the file can't be opened.
func openLogFile(path string) *logFile {
	l := &logFile{path: path, max: maxLogSize}
	if info, err := os.Stat(path); err == nil && info.Size() >= l.max {
		os.Rename(path, path+".1")
	}
	if !l.open() {
		return nil
	}
	return l
}

func (l *logFile) open() bool {
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		l.f, l.size = nil, 0
		return false
	}
	l.f, l.size = f, 0
	if info, err := f.Stat(); err == nil {
		l.size = info.Size()
	}
	return true
}

// Write appends p, rotating first when p would take the log past its limit.
func (l *logFile) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f != nil && l.size > 0 && l.size+int64(len(p)) > l.max {
		// Windows can't rename an open file, so close it first.
		l.f.Close()
		os.Rename(l.path, l.path+".1")
		l.open()
	}
	if l.f == nil {
		return 0, os.ErrClosed
	}
	n, err := l.f.Write(p)
	l.size += int64(n)
	return n, err
}

// Close closes the current file.
func (l *logFile) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return nil
	}
	err := l.f.Close()
	l.f = nil
	return err
}
