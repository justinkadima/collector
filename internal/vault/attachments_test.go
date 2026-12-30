package vault

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type failAssetReader struct{}

func (failAssetReader) Read(p []byte) (int, error) {
	copy(p, "partial")
	return 7, errors.New("synthetic input failure")
}

func TestStoreAttachmentConcurrencyAndCleanup(t *testing.T) {
	root := t.TempDir()
	v1, _ := New(root)
	v2, _ := New(root)
	var wg sync.WaitGroup
	results := make(chan string, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			v := v1
			if i%2 == 1 {
				v = v2
			}
			rel, err := v.StoreAttachment("Café 100%.png", strings.NewReader(fmt.Sprint(i)))
			if err != nil {
				t.Error(err)
				return
			}
			results <- rel
		}(i)
	}
	wg.Wait()
	close(results)
	seen, bytes := map[string]bool{}, map[string]bool{}
	for rel := range results {
		if seen[rel] {
			t.Fatalf("duplicate %s", rel)
		}
		seen[rel] = true
		abs, err := v1.FilePath(rel)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(abs)
		if err != nil {
			t.Fatal(err)
		}
		bytes[string(raw)] = true
	}
	if len(seen) != 12 || len(bytes) != 12 {
		t.Fatalf("lost or duplicate attachment: %v %v", seen, bytes)
	}
	if _, err := v1.StoreAttachment("Café 100%.png", failAssetReader{}); err == nil {
		t.Fatal("failing input succeeded")
	}
	entries, err := os.ReadDir(filepath.Join(root, "attachments"))
	if err != nil || len(entries) != 12 {
		t.Fatalf("partial file or existing loss: %v %v", entries, err)
	}
	for _, p := range []string{"../outside.png", "/file.png", "dir/file.png", ".hidden", "a\\b.png"} {
		if _, err := v1.StoreAttachment(p, strings.NewReader("bad")); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%q: %v", p, err)
		}
	}
}

func TestAttachmentSymlinkAndCanonicalPath(t *testing.T) {
	root := t.TempDir()
	v, _ := New(root)
	trashWrite(t, root, "assets/space file.png", "bytes")
	for _, p := range []string{"/assets/space file.png", "assets/../assets/space file.png", "../outside.png", "assets\\space file.png"} {
		if _, err := v.FilePath(p); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s: %v", p, err)
		}
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "attachments")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := v.StoreAttachment("escape.png", strings.NewReader("bad")); !errors.Is(err, ErrInvalid) {
		t.Fatalf("symlink attachment directory: %v", err)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("outside writes: %+v", entries)
	}
}
