package vault

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// lockWrite protects both goroutines and other Collector/MCP processes that
// edit this vault. The empty lock file holds no notes or metadata; the OS
// releases its advisory lock when a process closes or exits. Do not delete the
// lock file while a Collector process may have it open.
func (v *Vault) lockWrite() (func(), error) {
	v.mu.Lock()
	fail := func(err error) (func(), error) {
		v.mu.Unlock()
		return nil, err
	}
	if info, err := os.Lstat(v.MetaDir()); err == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fail(fmt.Errorf("unsafe vault metadata directory"))
		}
	} else if !os.IsNotExist(err) {
		return fail(err)
	}
	if err := os.MkdirAll(v.MetaDir(), 0o755); err != nil {
		return fail(err)
	}
	path := filepath.Join(v.MetaDir(), "write.lock")
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return fail(fmt.Errorf("unsafe vault write lock"))
		}
	} else if !os.IsNotExist(err) {
		return fail(err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fail(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		ok, err := tryExclusive(f)
		if err != nil {
			_ = f.Close()
			return fail(fmt.Errorf("lock vault: %w", err))
		}
		if ok {
			return func() {
				_ = f.Close()
				v.mu.Unlock()
			}, nil
		}
		if time.Now().After(deadline) {
			_ = f.Close()
			return fail(fmt.Errorf("vault is busy with another write; retry"))
		}
		time.Sleep(10 * time.Millisecond)
	}
}
