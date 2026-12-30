package index

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/justinkadima/collector/internal/vault"
)

func writeFixture(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func sourceSnapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == ".collector/index.db" || rel == ".collector/index.db-wal" || rel == ".collector/index.db-shm" {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[rel] = string(raw)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestRebuildVaultPreservesUserFilesAndRepairsSearch(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "A.md"), "Oldalpha body\n")
	writeFixture(t, filepath.Join(root, "B.md"), "Oldbeta body\n")
	writeFixture(t, filepath.Join(root, "D.md"), "Deletedtext\n")
	writeFixture(t, filepath.Join(root, "attachments", "binary.dat"), "\x00\xff\x01")
	if got, err := RebuildVault(root); err != nil || got != 3 {
		t.Fatalf("initial rebuild: count=%d err=%v", got, err)
	}
	v, err := vault.New(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Delete("D.md"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(root, "A.md"), filepath.Join(root, "Renamed.md")); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(root, "B.md"), "Freshbeta body\n")
	writeFixture(t, filepath.Join(root, ".collector", "other-data"), "keep this")
	before := sourceSnapshot(t, root)
	hasTrash := false
	for rel := range before {
		if strings.HasPrefix(rel, ".collector/trash/") {
			hasTrash = true
		}
	}
	if !hasTrash {
		t.Fatal("fixture did not create trash")
	}
	if got, err := RebuildVault(root); err != nil || got != 2 {
		t.Fatalf("second rebuild: count=%d err=%v", got, err)
	}
	ix, err := Open(v.IndexPath())
	if err != nil {
		t.Fatal(err)
	}
	defer ix.Close()
	for query, want := range map[string]string{"Freshbeta": "B.md", "Oldalpha": "Renamed.md", "Oldbeta": "", "Deletedtext": ""} {
		hits, err := ix.Search(query, 10)
		if err != nil {
			t.Fatal(err)
		}
		if want == "" && len(hits) != 0 {
			t.Fatalf("stale query %q: %+v", query, hits)
		}
		if want != "" && (len(hits) != 1 || hits[0].Path != want) {
			t.Fatalf("query %q: %+v, want %s", query, hits, want)
		}
	}
	if after := sourceSnapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Fatal("rebuild changed a note, attachment, trash or unrelated metadata file")
	}
}

func TestRebuildVaultNeverFollowsIndexSymlink(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside")
	writeFixture(t, outside, "must not change")
	meta := filepath.Join(root, ".collector")
	if err := os.MkdirAll(meta, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(meta, "index.db")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := RebuildVault(root); err == nil {
		t.Fatal("expected symlink refusal")
	}
	b, err := os.ReadFile(outside)
	if err != nil || string(b) != "must not change" {
		t.Fatalf("outside file changed: %q %v", b, err)
	}
}

func TestRebuildVaultReportsCorruptionWithoutDeletingTrash(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, ".collector", "index.db"), "this is not a SQLite database")
	writeFixture(t, filepath.Join(root, ".collector", "trash", "saved.md"), "recoverable")
	if _, err := RebuildVault(root); err == nil {
		t.Fatal("expected corrupt index error")
	}
	for path, want := range map[string]string{"index.db": "this is not a SQLite database", "trash/saved.md": "recoverable"} {
		raw, err := os.ReadFile(filepath.Join(root, ".collector", filepath.FromSlash(path)))
		if err != nil || string(raw) != want {
			t.Fatalf("%s was changed: %q %v", path, raw, err)
		}
	}
}
