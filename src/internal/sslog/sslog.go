// Package sslog provides a small size-bounded rotating text log.
package sslog

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// Rotating writes to dir/base, rotates at maxBytes, and keeps backups older files.
type Rotating struct {
	mu       sync.Mutex
	path     string
	maxBytes int64
	backups  int
	file     *os.File
	size     int64
	closed   bool
}

func Open(dir, base string, maxBytes int64, backups int) (*Rotating, error) {
	if base == "" || filepath.Base(base) != base {
		return nil, errors.New("invalid log name")
	}
	if maxBytes < 1024 {
		maxBytes = 1024
	}
	if backups < 0 {
		backups = 0
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	_ = os.Chmod(dir, 0o700)
	path := filepath.Join(dir, base)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	_ = os.Chmod(path, 0o600)
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	return &Rotating{path: path, maxBytes: maxBytes, backups: backups, file: file, size: info.Size()}, nil
}

func (l *Rotating) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return 0, os.ErrClosed
	}
	if len(p) == 0 {
		return 0, nil
	}
	written := 0
	for len(p) > 0 {
		if l.size > 0 && l.size+int64(len(p)) > l.maxBytes {
			if err := l.rotateLocked(); err != nil {
				return written, err
			}
		}
		remaining := l.maxBytes - l.size
		if remaining <= 0 {
			if err := l.rotateLocked(); err != nil {
				return written, err
			}
			remaining = l.maxBytes
		}
		part := p
		if int64(len(part)) > remaining {
			part = part[:remaining]
		}
		n, err := l.file.Write(part)
		written += n
		l.size += int64(n)
		if err != nil {
			return written, err
		}
		p = p[n:]
	}
	return written, nil
}

func (l *Rotating) rotateLocked() error {
	if l.file != nil {
		if err := l.file.Close(); err != nil {
			return err
		}
		l.file = nil
	}
	if l.backups > 0 {
		oldest := l.backupName(l.backups)
		_ = os.Remove(oldest)
		for index := l.backups - 1; index >= 1; index-- {
			_ = os.Rename(l.backupName(index), l.backupName(index+1))
		}
		_ = os.Rename(l.path, l.backupName(1))
	} else {
		_ = os.Remove(l.path)
	}
	file, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_ = os.Chmod(l.path, 0o600)
	l.file = file
	l.size = 0
	return nil
}

func (l *Rotating) backupName(index int) string {
	return l.path + "." + strconv.Itoa(index)
}

// Tail returns at most maxLines most-recent lines from backups and current log.
// Each returned line is bounded to maxLineBytes. No data is written back.
func (l *Rotating) Tail(maxLines, maxLineBytes int) ([]string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if maxLines <= 0 {
		return []string{}, nil
	}
	if maxLineBytes < 64 {
		maxLineBytes = 64
	}
	paths := make([]string, 0, l.backups+1)
	for index := l.backups; index >= 1; index-- {
		paths = append(paths, l.backupName(index))
	}
	paths = append(paths, l.path)
	lines := make([]string, 0)
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, err
		}
		text := strings.ReplaceAll(string(data), "\r\n", "\n")
		for _, line := range strings.Split(text, "\n") {
			if line == "" {
				continue
			}
			if len(line) > maxLineBytes {
				line = line[:maxLineBytes] + " …"
			}
			lines = append(lines, line)
		}
	}
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return lines, nil
}

// Clear truncates the current file and removes rotated backups.
func (l *Rotating) Clear() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return os.ErrClosed
	}
	for index := 1; index <= l.backups; index++ {
		if err := os.Remove(l.backupName(index)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if l.file != nil {
		if err := l.file.Close(); err != nil {
			return err
		}
		l.file = nil
	}
	if err := os.Remove(l.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	file, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_ = os.Chmod(l.path, 0o600)
	l.file = file
	l.size = 0
	return nil
}

func (l *Rotating) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil
	}
	l.closed = true
	if l.file == nil {
		return nil
	}
	return l.file.Close()
}
