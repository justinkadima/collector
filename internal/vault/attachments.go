package vault

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// StoreAttachment commits a complete attachment to a unique, regular path
// inside the vault. Cooperating Collector processes share the write lock;
// the final non-replacing move also refuses a racing external destination.
func (v *Vault) StoreAttachment(name string, body io.Reader) (string, error) {
	if filepath.Base(name) != name || strings.Contains(name, "/") || !validLinkPath("attachments/"+name) {
		return "", ErrInvalid
	}
	unlock, err := v.lockWrite()
	if err != nil {
		return "", err
	}
	defer unlock()
	dir, info, err := checkedPath(v.root, "attachments", false)
	if os.IsNotExist(err) {
		dir = filepath.Join(v.root, "attachments")
		if err := os.Mkdir(dir, 0o755); err != nil && !os.IsExist(err) {
			return "", err
		}
		dir, info, err = checkedPath(v.root, "attachments", false)
	}
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", ErrInvalid
	}
	f, err := os.CreateTemp(dir, ".incoming-*")
	if err != nil {
		return "", err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := io.Copy(f, body); err != nil {
		_ = f.Close()
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for n := 1; n <= 10000; n++ {
		candidate := name
		if n > 1 {
			candidate = fmt.Sprintf("%s-%d%s", stem, n, ext)
		}
		dst := filepath.Join(dir, candidate)
		_, err := os.Lstat(dst)
		if err == nil {
			continue
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		if err := renameNoReplace(tmp, dst); err != nil {
			if errors.Is(err, fs.ErrExist) {
				continue
			}
			return "", err
		}
		return "attachments/" + candidate, nil
	}
	return "", ErrConflict
}
