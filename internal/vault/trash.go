package vault

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

const trashStamp = "20060102-150405"
const trashOrigin = ".origin" // original path only, never note contents

var errTrashParentNotDir = fmt.Errorf("%w: parent component is not a folder", ErrInvalid)

type TrashEntry struct {
	ID        string    `json:"id"`
	Path      string    `json:"path"`
	Dir       bool      `json:"dir"`
	DeletedAt time.Time `json:"deletedAt"`
	Legacy    bool      `json:"legacy,omitempty"`
}

// A trash identifier is an exact slash-separated path, not a cleaned user
// input. Reject aliases, traversal, hidden paths and Windows drive/ADS syntax.
func (v *Vault) trashRel(rel string) (string, error) {
	if rel == "" || strings.ContainsAny(rel, "\\\x00") || !filepath.IsLocal(filepath.FromSlash(rel)) ||
		(len(rel) >= 3 && rel[1] == ':' && rel[2] == '/') {
		return "", ErrInvalid
	}
	if runtime.GOOS == "windows" {
		for _, part := range strings.Split(rel, "/") {
			if strings.TrimRight(part, " .") != part {
				return "", ErrInvalid
			}
		}
	}
	_, clean, err := v.resolve(rel)
	if err != nil || clean != rel {
		return "", ErrInvalid
	}
	return clean, nil
}

func bucketTime(name string) (time.Time, bool) {
	if len(name) < len(trashStamp) {
		return time.Time{}, false
	}
	t, err := time.Parse(trashStamp, name[:len(trashStamp)])
	if err != nil {
		return time.Time{}, false
	}
	if len(name) == len(trashStamp) {
		return t, true
	}
	suffix := name[len(trashStamp):]
	if len(suffix) < 2 || suffix[0] != '-' {
		return time.Time{}, false
	}
	for _, c := range suffix[1:] {
		if c < '0' || c > '9' {
			return time.Time{}, false
		}
	}
	return t, true
}

// checkedPath refuses symlinks at every component below the chosen root.
// Missing parent directories may be made only when explicitly requested.
func checkedPath(root, rel string, mkdir bool) (string, fs.FileInfo, error) {
	parts := strings.Split(rel, "/")
	cur := root
	for i, part := range parts {
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		last := i == len(parts)-1
		if os.IsNotExist(err) && mkdir && !last {
			if err := os.Mkdir(cur, 0o755); err != nil && !os.IsExist(err) {
				return "", nil, err
			}
			info, err = os.Lstat(cur)
		}
		if err != nil {
			return cur, nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", nil, ErrInvalid
		}
		if !last && !info.IsDir() {
			return "", nil, errTrashParentNotDir
		}
		if last {
			return cur, info, nil
		}
	}
	return "", nil, ErrInvalid
}

func safeTree(abs string) error {
	return filepath.WalkDir(abs, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && !d.Type().IsRegular() {
			return ErrInvalid
		}
		return nil
	})
}

func (v *Vault) trashRoot(create bool) (string, error) {
	root, info, err := checkedPath(v.root, ".collector/trash", false)
	if os.IsNotExist(err) && create {
		// lockWrite already created and checked .collector.
		root = filepath.Join(v.MetaDir(), "trash")
		if err := os.Mkdir(root, 0o700); err != nil && !os.IsExist(err) {
			return "", err
		}
		root, info, err = checkedPath(v.root, ".collector/trash", false)
	}
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", ErrInvalid
	}
	return root, nil
}

// Delete moves bytes, never overwrites a previous deletion, and records the
// exact root of the deleted object. The old timestamp/path layout remains
// readable, and the new bucket adds only an original-path marker.
func (v *Vault) Delete(rel string) error {
	unlock, err := v.lockWrite()
	if err != nil {
		return err
	}
	defer unlock()
	clean, err := v.trashRel(rel)
	if err != nil {
		return err
	}
	abs, _, err := checkedPath(v.root, clean, false)
	if os.IsNotExist(err) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if err := safeTree(abs); err != nil {
		return err
	}
	root, err := v.trashRoot(true)
	if err != nil {
		return err
	}
	bucket, err := os.MkdirTemp(root, time.Now().UTC().Format(trashStamp)+"-")
	if err != nil {
		return err
	}
	// The marker is written before moving the object. If interrupted before
	// the move, the empty bucket will not be listed as a recoverable object.
	if err := os.WriteFile(filepath.Join(bucket, trashOrigin), []byte(clean), 0o600); err != nil {
		return err
	}
	dst := filepath.Join(bucket, filepath.FromSlash(clean))
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	if err := renameNoReplace(abs, dst); err != nil {
		return err
	}
	for d := filepath.Dir(abs); d != v.root; d = filepath.Dir(d) {
		if err := os.Remove(d); err != nil {
			break
		}
	}
	return nil
}

func (v *Vault) origin(bucket string) (string, error) {
	marker := filepath.Join(bucket, trashOrigin)
	info, err := os.Lstat(marker)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() > 32768 {
		return "", ErrInvalid
	}
	raw, err := os.ReadFile(marker)
	if err != nil {
		return "", err
	}
	return v.trashRel(string(raw))
}

// Trash lists exactly the deleted objects for new buckets. Old buckets had
// no root marker; their visible directories and files can be independently
// recovered, including a whole legacy directory.
func (v *Vault) Trash() ([]TrashEntry, error) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	out := []TrashEntry{}
	root, err := v.trashRoot(false)
	if os.IsNotExist(err) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	buckets, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	for _, b := range buckets {
		stamp, valid := bucketTime(b.Name())
		if !valid || !b.IsDir() {
			continue
		}
		bucket := filepath.Join(root, b.Name())
		origin, err := v.origin(bucket)
		if err != nil {
			continue
		}
		add := func(rel string, dir, legacy bool) {
			out = append(out, TrashEntry{ID: b.Name() + "/" + rel, Path: rel, Dir: dir, DeletedAt: stamp, Legacy: legacy})
		}
		if origin != "" {
			abs, info, err := checkedPath(bucket, origin, false)
			if err == nil && safeTree(abs) == nil {
				add(origin, info.IsDir(), false)
			}
			continue
		}
		_ = filepath.WalkDir(bucket, func(abs string, d fs.DirEntry, err error) error {
			if err != nil || abs == bucket {
				return nil
			}
			rel, err := filepath.Rel(bucket, abs)
			if err != nil {
				return nil
			}
			rel = filepath.ToSlash(rel)
			if _, err := v.trashRel(rel); err != nil {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() || d.Type().IsRegular() {
				add(rel, d.IsDir(), true)
			}
			return nil
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].DeletedAt.Equal(out[j].DeletedAt) {
			return out[i].DeletedAt.After(out[j].DeletedAt)
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

// Restore never merges directories or replaces an existing path. An occupied
// destination requires an explicit alternative. Legacy buckets are supported;
// no other object from a bucket is moved or purged.
func (v *Vault) Restore(id, target string) (TrashEntry, error) {
	unlock, err := v.lockWrite()
	if err != nil {
		return TrashEntry{}, err
	}
	defer unlock()
	name, rel, ok := strings.Cut(id, "/")
	stamp, valid := bucketTime(name)
	if !ok || !valid {
		return TrashEntry{}, ErrInvalid
	}
	rel, err = v.trashRel(rel)
	if err != nil {
		return TrashEntry{}, err
	}
	root, err := v.trashRoot(false)
	if os.IsNotExist(err) {
		return TrashEntry{}, ErrNotFound
	}
	if err != nil {
		return TrashEntry{}, err
	}
	bucket, info, err := checkedPath(root, name, false)
	if os.IsNotExist(err) {
		return TrashEntry{}, ErrNotFound
	}
	if err != nil {
		return TrashEntry{}, err
	}
	if !info.IsDir() {
		return TrashEntry{}, ErrInvalid
	}
	origin, err := v.origin(bucket)
	if err != nil {
		return TrashEntry{}, err
	}
	if origin != "" && rel != origin {
		return TrashEntry{}, ErrInvalid
	}
	src, info, err := checkedPath(bucket, rel, false)
	if os.IsNotExist(err) {
		return TrashEntry{}, ErrNotFound
	}
	if err != nil {
		return TrashEntry{}, err
	}
	if err := safeTree(src); err != nil {
		return TrashEntry{}, err
	}
	if target == "" {
		target = rel
	}
	target, err = v.trashRel(target)
	if err != nil {
		return TrashEntry{}, err
	}
	// Preserve file extensions (especially .md) when choosing another name.
	if !info.IsDir() && !strings.EqualFold(filepath.Ext(src), filepath.Ext(target)) {
		return TrashEntry{}, ErrInvalid
	}
	dst, _, err := checkedPath(v.root, target, true)
	if err == nil || errors.Is(err, errTrashParentNotDir) {
		return TrashEntry{}, fmt.Errorf("%w: restore destination already exists", ErrConflict)
	}
	if !os.IsNotExist(err) {
		return TrashEntry{}, err
	}
	if err := renameNoReplace(src, dst); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return TrashEntry{}, fmt.Errorf("%w: restore destination already exists", ErrConflict)
		}
		return TrashEntry{}, err
	}
	// Remove only empty wrappers and our marker, never a sibling deletion.
	for d := filepath.Dir(src); d != bucket; d = filepath.Dir(d) {
		if err := os.Remove(d); err != nil {
			break
		}
	}
	if origin != "" {
		_ = os.Remove(filepath.Join(bucket, trashOrigin))
	}
	_ = os.Remove(bucket)
	return TrashEntry{ID: id, Path: target, Dir: info.IsDir(), DeletedAt: stamp, Legacy: origin == ""}, nil
}
