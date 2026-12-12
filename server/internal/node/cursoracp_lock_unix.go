//go:build !windows

package node

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

// cursorACPSessionLock holds a non-blocking advisory flock on <sessionDir>/.persona-acp.lock
// so two Persona processes never open the same Cursor ACP session concurrently.
type cursorACPSessionLock struct {
	f *os.File
}

func acquireCursorACPSessionLock(sessionDir string) (*cursorACPSessionLock, error) {
	if sessionDir == "" {
		return nil, nil
	}
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		return nil, err
	}
	lockPath := filepath.Join(sessionDir, cursorACPLockName)
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, err
	}
	return &cursorACPSessionLock{f: f}, nil
}

func (l *cursorACPSessionLock) Release() {
	if l == nil || l.f == nil {
		return
	}
	_ = syscall.Flock(int(l.f.Fd()), syscall.LOCK_UN)
	_ = l.f.Close()
	l.f = nil
}

// defaultCursorACPExternalOpen inspects /proc/<pid>/fd on Linux to detect an external
// cursor-agent (or other) process holding store.db / store.db-wal open.
func defaultCursorACPExternalOpen(storeDB string, ownChildPID int) (int, bool) {
	if storeDB == "" || runtime.GOOS != "linux" {
		return 0, false
	}
	cleanDB := filepath.Clean(storeDB)
	walPath := cleanDB + "-wal"
	shmPath := cleanDB + "-shm"
	selfPID := os.Getpid()
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0, false
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 || pid == selfPID || (ownChildPID > 0 && pid == ownChildPID) {
			continue
		}
		files, ok := agyOpenFiles(nil, pid)
		if !ok {
			continue
		}
		for _, target := range files {
			t := strings.TrimSuffix(target, " (deleted)")
			if t == cleanDB || t == walPath || t == shmPath {
				return pid, true
			}
		}
	}
	return 0, false
}
