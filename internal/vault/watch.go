package vault

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// WatchPages returns the current readable Markdown files at a canonical
// path, or throughout a directory. A missing or replaced-by-symlink path has
// no pages. An I/O error is not an empty subtree: callers must not remove
// index entries on that basis. Neither symlinks nor ignored dirs are followed.
func (v *Vault) WatchPages(rel string) (pages []Page, directory bool, err error) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	abs := v.root
	if rel != "" {
		if !validLinkPath(rel) {
			return nil, false, ErrInvalid
		}
		var info fs.FileInfo
		abs, info, err = checkedPath(v.root, rel, false)
		if os.IsNotExist(err) || errors.Is(err, ErrInvalid) || errors.Is(err, errTrashParentNotDir) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		if !info.IsDir() {
			if info.Mode().IsRegular() && strings.EqualFold(filepath.Ext(rel), ".md") {
				p, err := v.readLocked(rel)
				if err != nil {
					return nil, false, err
				}
				return []Page{p}, false, nil
			}
			return nil, false, nil
		}
	}
	// Match Tree's depth limit and ignore rules; never read symlink entries.
	err = filepath.WalkDir(abs, func(filename string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		r, err := filepath.Rel(v.root, filename)
		if err != nil {
			return err
		}
		r = filepath.ToSlash(r)
		if filename != abs && (strings.HasPrefix(d.Name(), ".") || ignoredDirs[d.Name()]) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if strings.Count(r, "/") >= 24 {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || !strings.EqualFold(filepath.Ext(filename), ".md") {
			return nil
		}
		// Recheck ancestors before reading; the observed entry may have
		// changed independently since WalkDir enumerated it.
		_, info, err := checkedPath(v.root, r, false)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		p, err := v.readLocked(r)
		if err != nil {
			return err
		}
		pages = append(pages, p)
		return nil
	})
	return pages, true, err
}
