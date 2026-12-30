package index

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/justinkadima/collector/internal/vault"
)

// RebuildVault replaces only the derived search tables in a chosen vault.
// Run when Collector and MCP clients are closed; never remove .collector
// because its trash is user data. SQLite makes ReplaceAll transactional.
func RebuildVault(root string) (int, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return 0, err
	}
	// Reject unexpected metadata links instead of writing a cache outside the
	// selected vault. Check the legacy directory too, before vault.New adopts it.
	for _, name := range []string{".collector", ".not1"} {
		if err := checkIndexPath(filepath.Join(abs, name), true); err != nil {
			return 0, err
		}
		for _, file := range []string{"index.db", "index.db-wal", "index.db-shm"} {
			if err := checkIndexPath(filepath.Join(abs, name, file), false); err != nil {
				return 0, err
			}
		}
	}
	v, err := vault.New(abs)
	if err != nil {
		return 0, fmt.Errorf("open vault: %w", err)
	}
	pages, err := v.AllPages()
	if err != nil {
		return 0, fmt.Errorf("read vault: %w", err)
	}
	ix, err := Open(v.IndexPath())
	if err != nil {
		return 0, fmt.Errorf("open index: %w; close Collector and MCP, then back up only index.db and its SQLite sidecars before retrying (keep .collector/trash)", err)
	}
	if err := ix.ReplaceAll(pages); err != nil {
		_ = ix.Close()
		return 0, fmt.Errorf("rebuild index: %w", err)
	}
	if err := ix.Close(); err != nil {
		return 0, fmt.Errorf("close index: %w", err)
	}
	return len(pages), nil
}

func checkIndexPath(path string, directory bool) error {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing symbolic link %s", path)
	}
	if (directory && !info.IsDir()) || (!directory && !info.Mode().IsRegular()) {
		return fmt.Errorf("unexpected file type at %s", path)
	}
	return nil
}
