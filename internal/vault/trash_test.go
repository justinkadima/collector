package vault

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func trashWrite(t *testing.T, root, rel, content string) {
	t.Helper()
	abs := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func trashRead(t *testing.T, root, rel, want string) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil || string(got) != want {
		t.Fatalf("%s: %q, %v; want %q", rel, got, err, want)
	}
}

func TestTrashRepeatedDeletionAndAlternative(t *testing.T) {
	root := t.TempDir()
	v, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	if entries, err := v.Trash(); err != nil || len(entries) != 0 {
		t.Fatalf("initial trash: %v %v", entries, err)
	}
	// Several deletions of the same path, typically in the same second.
	for i := 0; i < 12; i++ {
		trashWrite(t, root, "nested/page.md", fmt.Sprintf("original %d", i))
		if err := v.Delete("nested/page.md"); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := v.Trash()
	if err != nil || len(entries) != 12 {
		t.Fatalf("entries: %v %v", entries, err)
	}
	seen := map[string]bool{}
	for _, e := range entries {
		if e.Path != "nested/page.md" || e.Dir || e.Legacy || time.Since(e.DeletedAt) > time.Minute || seen[e.ID] {
			t.Fatalf("bad entry: %+v", e)
		}
		seen[e.ID] = true
	}
	trashWrite(t, root, "nested/page.md", "live, not replaceable")
	if _, err := v.Restore(entries[0].ID, ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("occupied restore: %v", err)
	}
	trashRead(t, root, "nested/page.md", "live, not replaceable")
	restored := map[string]bool{}
	for i, e := range entries {
		target := fmt.Sprintf("recovered/page-%d.md", i)
		out, err := v.Restore(e.ID, target)
		if err != nil || out.Path != target {
			t.Fatalf("restore: %+v, %v", out, err)
		}
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(target)))
		if err != nil || restored[string(raw)] || !strings.HasPrefix(string(raw), "original ") {
			t.Fatalf("restore bytes %q, %v", raw, err)
		}
		restored[string(raw)] = true
	}
	if len(restored) != 12 {
		t.Fatal(restored)
	}
	if entries, err := v.Trash(); err != nil || len(entries) != 0 {
		t.Fatalf("trash after restores: %v %v", entries, err)
	}
	if _, err := v.Restore(entriesIDForTest(), ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing restore: %v", err)
	}
}

func entriesIDForTest() string { return "20261230-100000/nonexistent.md" }

func TestTrashFolderAndLegacyRecovery(t *testing.T) {
	root := t.TempDir()
	v, _ := New(root)
	trashWrite(t, root, "folder/nested/Note.md", "---\ncustom: keep\n---\n\n[[Other]]\n")
	trashWrite(t, root, "folder/nested/photo.bin", "\x00\xff\x01")
	trashWrite(t, root, "folder/.hidden", "hidden bytes")
	if err := v.Delete("folder"); err != nil {
		t.Fatal(err)
	}
	entries, err := v.Trash()
	if err != nil || len(entries) != 1 || !entries[0].Dir || entries[0].Path != "folder" {
		t.Fatalf("folder: %+v %v", entries, err)
	}
	if _, err := v.Restore(entries[0].ID+"/nested/Note.md", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("partial new object: %v", err)
	}
	// An occupied empty folder is an actual collision, not a merge.
	if err := os.Mkdir(filepath.Join(root, "folder"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Restore(entries[0].ID, ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("folder collision: %v", err)
	}
	if _, err := v.Restore(entries[0].ID, "Recovered"); err != nil {
		t.Fatal(err)
	}
	trashRead(t, root, "Recovered/nested/Note.md", "---\ncustom: keep\n---\n\n[[Other]]\n")
	trashRead(t, root, "Recovered/nested/photo.bin", "\x00\xff\x01")
	trashRead(t, root, "Recovered/.hidden", "hidden bytes")
	legacy := ".collector/trash/20261101-123456/"
	trashWrite(t, root, legacy+"old/first.md", "first")
	trashWrite(t, root, legacy+"old/second.md", "second")
	trashWrite(t, root, legacy+"standalone.md", "standalone")
	entries, err = v.Trash()
	if err != nil || len(entries) != 4 {
		t.Fatalf("legacy list: %+v %v", entries, err)
	}
	for _, e := range entries {
		if !e.Legacy || e.DeletedAt.Format(trashStamp) != "20261101-123456" {
			t.Fatal(e)
		}
	}
	if _, err := v.Restore("20261101-123456/old/first.md", ""); err != nil {
		t.Fatal(err)
	}
	trashRead(t, root, "old/first.md", "first")
	trashRead(t, root, legacy+"old/second.md", "second")
	if _, err := v.Restore("20261101-123456/old", "RecoveredOld"); err != nil {
		t.Fatal(err)
	}
	trashRead(t, root, "RecoveredOld/second.md", "second")
	trashRead(t, root, legacy+"standalone.md", "standalone")
}

func TestTrashInvalidPathsAndSymlinks(t *testing.T) {
	root := t.TempDir()
	v, _ := New(root)
	trashWrite(t, root, "safe.md", "source")
	if err := v.Delete("safe.md"); err != nil {
		t.Fatal(err)
	}
	entries, _ := v.Trash()
	id := entries[0].ID
	for _, bad := range []string{"", "../safe.md", "20261230-100000/../safe.md", "20261230-100000/.collector/index.db", "/20261230-100000/safe.md", "x/safe.md", "20261230-100000/./safe.md", "20261230-100000/a\\safe.md"} {
		if _, err := v.Restore(bad, ""); !errors.Is(err, ErrInvalid) {
			t.Errorf("invalid ID %q: %v", bad, err)
		}
	}
	for _, bad := range []string{"../outside.md", "/safe.md", "folder/../safe.md", ".collector/secret.md", "C:/x.md", "x.txt", "folder\\safe.md"} {
		if _, err := v.Restore(id, bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("invalid target %q: %v", bad, err)
		}
	}
	if runtime.GOOS == "windows" {
		if _, err := v.Restore(id, "safe.md:stream"); !errors.Is(err, ErrInvalid) {
			t.Errorf("Windows ADS target: %v", err)
		}
	} else {
		// Colons are normal filename characters on Unix, and older
		// Collector versions allowed them. Do not strand those notes.
		trashWrite(t, root, "Meeting:notes.md", "colon name")
		if err := v.Delete("Meeting:notes.md"); err != nil {
			t.Fatal(err)
		}
		items, err := v.Trash()
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range items {
			if item.Path == "Meeting:notes.md" {
				if _, err := v.Restore(item.ID, ""); err != nil {
					t.Fatal(err)
				}
			}
		}
		trashRead(t, root, "Meeting:notes.md", "colon name")
	}
	trashWrite(t, root, "occupied", "file, not folder")
	if _, err := v.Restore(id, "occupied/safe.md"); !errors.Is(err, ErrConflict) {
		t.Fatalf("occupied parent: %v", err)
	}
	trashRead(t, root, "occupied", "file, not folder")
	outside := t.TempDir()
	trashWrite(t, outside, "outside.md", "outside")
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := v.Restore(id, "link/outside.md"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("target symlink: %v", err)
	}
	if err := v.Delete("link/outside.md"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("delete symlink: %v", err)
	}
	trashRead(t, outside, "outside.md", "outside")
	bucket := filepath.Join(root, ".collector", "trash", "20261101-123456")
	if err := os.Mkdir(bucket, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(bucket, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Restore("20261101-123456/link/outside.md", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("source symlink: %v", err)
	}
	if _, err := v.Restore("20261101-123456/link", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("source symlink root: %v", err)
	}
	entries, err := v.Trash()
	if err != nil || len(entries) != 1 || entries[0].ID != id {
		t.Fatalf("unsafe trash surfaced: %+v %v", entries, err)
	}
	if err := os.Mkdir(filepath.Join(bucket, "folder"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "outside.md"), filepath.Join(bucket, "folder", "outside.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Restore("20261101-123456/folder", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("nested source symlink: %v", err)
	}
	trashRead(t, outside, "outside.md", "outside")
}

func TestTrashConcurrentRestoreAndNoReplace(t *testing.T) {
	root := t.TempDir()
	v1, _ := New(root)
	v2, _ := New(root)
	for _, name := range []string{"one", "two"} {
		trashWrite(t, root, name+".md", name)
		if err := v1.Delete(name + ".md"); err != nil {
			t.Fatal(err)
		}
	}
	entries, _ := v1.Trash()
	if len(entries) != 2 {
		t.Fatal(entries)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i, v := range []*Vault{v1, v2} {
		wg.Add(1)
		go func(v *Vault, id string) { defer wg.Done(); _, err := v.Restore(id, "same.md"); errs <- err }(v, entries[i].ID)
	}
	wg.Wait()
	close(errs)
	success, conflicts := 0, 0
	for err := range errs {
		if err == nil {
			success++
		} else if errors.Is(err, ErrConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || conflicts != 1 {
		t.Fatalf("success %d, conflict %d", success, conflicts)
	}
	if remain, err := v1.Trash(); err != nil || len(remain) != 1 {
		t.Fatalf("leftover %+v %v", remain, err)
	}
	for _, dir := range []bool{false, true} {
		src, dst := filepath.Join(root, "src"), filepath.Join(root, "dst")
		if dir {
			if err := os.Mkdir(src, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(dst, 0o755); err != nil {
				t.Fatal(err)
			}
		} else {
			trashWrite(t, root, "src", "source")
			trashWrite(t, root, "dst", "existing")
		}
		if err := renameNoReplace(src, dst); err == nil {
			t.Fatal("no-replace overwrote existing path")
		}
		if _, err := os.Stat(src); err != nil {
			t.Fatal(err)
		}
		if !dir {
			trashRead(t, root, "dst", "existing")
		}
		_ = os.Remove(src)
		_ = os.Remove(dst)
	}
}
