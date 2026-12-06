package supplychain

import (
	"errors"
	"fmt"
	"os"
	"time"
)

// Lock file timing. A lock older than lockStale belongs to a process that
// died while holding it.
const (
	lockStale   = 30 * time.Second
	lockTimeout = 10 * time.Second
	lockRetry   = 15 * time.Millisecond
)

// lockFile takes an exclusive advisory lock next to the ledger so two Atlas
// processes (or two stores of the same file) never interleave a
// read-modify-write. The returned function releases it.
func lockFile(path string) (func(), error) {
	deadline := time.Now().Add(lockTimeout)
	for {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			fmt.Fprintf(f, "%d\n", os.Getpid())
			_ = f.Close()
			return func() { _ = os.Remove(path) }, nil
		}
		if !errors.Is(err, os.ErrExist) && !errors.Is(err, os.ErrPermission) {
			return nil, fmt.Errorf("lock ledger: %w", err)
		}
		if info, statErr := os.Stat(path); statErr == nil && time.Since(info.ModTime()) > lockStale {
			_ = os.Remove(path)
			continue
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("lock ledger: %s is held by another process", path)
		}
		time.Sleep(lockRetry)
	}
}

// renameWithRetry replaces dst with src. On Windows a rename can fail for a
// moment while another process has the destination open for reading.
func renameWithRetry(src, dst string) error {
	var err error
	for range 40 {
		if err = os.Rename(src, dst); err == nil {
			return nil
		}
		time.Sleep(lockRetry)
	}
	return err
}
