package vault

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func revisionVault(t *testing.T) (*Vault, Page) {
	t.Helper()
	v, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, err := v.Write(WriteInput{Path: "A.md", Title: "A", Body: "before", Tags: []string{"old"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Hash) != 64 {
		t.Fatalf("invalid content revision %q", p.Hash)
	}
	return v, p
}

func replaceKeepingTimestamp(t *testing.T, abs string, change func(string) string) string {
	t.Helper()
	st, err := os.Stat(abs)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(abs)
	if err != nil {
		t.Fatal(err)
	}
	next := change(string(raw))
	if next == string(raw) {
		t.Fatal("fixture did not change")
	}
	if err := os.WriteFile(abs, []byte(next), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(abs, st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
	return next
}

func TestRevisionRejectsSameTimestampTextAndMetadataChanges(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(string) string
	}{
		{"text", func(s string) string { return strings.Replace(s, "before", "extern", 1) }},
		{"metadata", func(s string) string { return strings.Replace(s, "tags: [old]", "tags: [new]", 1) }},
		{"unknown frontmatter", func(s string) string {
			return strings.Replace(s, "---\n", "---\ncustom: external\n", 1)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v, p := revisionVault(t)
			abs := filepath.Join(v.Root(), "A.md")
			want := replaceKeepingTimestamp(t, abs, tc.change)
			external, err := v.Read(p.Path)
			if err != nil || external.ModTime != p.ModTime || external.Hash == p.Hash {
				t.Fatalf("same-time revision fixture: old=%+v new=%+v err=%v", p, external, err)
			}
			_, err = v.Write(WriteInput{Path: p.Path, Title: "Renamed", Body: "stale",
				Expect: p.ModTime, ExpectRevision: p.Hash, RequireExisting: true})
			if !errors.Is(err, ErrConflict) {
				t.Fatalf("stale revision accepted: %v", err)
			}
			raw, err := os.ReadFile(abs)
			if err != nil || string(raw) != want {
				t.Fatalf("external edit changed: %q, %v", raw, err)
			}
			if _, err := os.Stat(filepath.Join(v.Root(), "Renamed.md")); !os.IsNotExist(err) {
				t.Fatalf("conflicting save renamed page: %v", err)
			}
		})
	}
}

func TestRevisionRejectsMissingPageEvenForExplicitOverwrite(t *testing.T) {
	v, p := revisionVault(t)
	if err := os.Remove(filepath.Join(v.Root(), p.Path)); err != nil {
		t.Fatal(err)
	}
	for _, in := range []WriteInput{
		{Path: p.Path, Body: "stale", ExpectRevision: p.Hash},
		{Path: p.Path, Body: "stale", Expect: p.ModTime},
		{Path: p.Path, Body: "forced", RequireExisting: true},
	} {
		if _, err := v.Write(in); !errors.Is(err, ErrConflict) {
			t.Fatalf("missing page write: %+v err=%v", in, err)
		}
		if _, err := os.Stat(filepath.Join(v.Root(), p.Path)); !os.IsNotExist(err) {
			t.Fatalf("page was resurrected: %v", err)
		}
	}
}

func TestRevisionAcceptsByteIdenticalTouchAndRenaming(t *testing.T) {
	v, p := revisionVault(t)
	abs := filepath.Join(v.Root(), p.Path)
	st, err := os.Stat(abs)
	if err != nil {
		t.Fatal(err)
	}
	touch := st.ModTime().Add(2 * time.Second)
	if err := os.Chtimes(abs, touch, touch); err != nil {
		t.Fatal(err)
	}
	next, err := v.Write(WriteInput{Path: p.Path, Title: "Renamed", Body: "new",
		Expect: p.ModTime, ExpectRevision: p.Hash, RequireExisting: true})
	if err != nil || next.Path != "Renamed.md" || next.Hash == p.Hash {
		t.Fatalf("touch/rename: %+v, %v", next, err)
	}
	if _, err := v.Write(WriteInput{Path: p.Path, Body: "stale", ExpectRevision: p.Hash}); !errors.Is(err, ErrConflict) {
		t.Fatalf("old path recreated after rename: %v", err)
	}
	if _, err := v.Write(WriteInput{Path: next.Path, Title: "renamed", Body: "case rename",
		ExpectRevision: next.Hash, RequireExisting: true}); err != nil {
		t.Fatalf("case-only rename: %v", err)
	}
}

func TestRevisionSerializesIndependentVaultWriters(t *testing.T) {
	v, p := revisionVault(t)
	other, err := New(v.Root())
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 30; i++ {
		start := make(chan struct{})
		results := make(chan error, 2)
		var wg sync.WaitGroup
		for n, writer := range []*Vault{v, other} {
			wg.Add(1)
			go func(w *Vault, n int) {
				defer wg.Done()
				<-start
				body := "writer one"
				if n == 1 {
					body = "writer two"
				}
				_, err := w.Write(WriteInput{Path: p.Path, Body: body,
					ExpectRevision: p.Hash, RequireExisting: true})
				results <- err
			}(writer, n)
		}
		close(start)
		wg.Wait()
		close(results)
		wins, conflicts := 0, 0
		for err := range results {
			switch {
			case err == nil:
				wins++
			case errors.Is(err, ErrConflict):
				conflicts++
			default:
				t.Fatal(err)
			}
		}
		// A write of exactly the same bytes can leave the revision unchanged
		// (frontmatter timestamps are second precision). Use distinct input on
		// each iteration below to avoid an accidental idempotent write.
		if wins != 1 || conflicts != 1 {
			t.Fatalf("iteration %d: wins=%d conflicts=%d", i, wins, conflicts)
		}
		p, err = v.Read(p.Path)
		if err != nil {
			t.Fatal(err)
		}
		// Start the next contest from a third body, so both proposed writes
		// change the bytes even if the clock does not move.
		p, err = v.Write(WriteInput{Path: p.Path, Body: "between races", ExpectRevision: p.Hash})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestPreparedWriteRechecksBeforeReplacement(t *testing.T) {
	v, p := revisionVault(t)
	abs := filepath.Join(v.Root(), p.Path)
	external := "external edit during temp-file preparation"
	err := v.writeAtomicChecked(abs, "stale replacement", func() error {
		if err := os.WriteFile(abs, []byte(external), 0o644); err != nil {
			return err
		}
		return checkWriteRevision(abs, p.Hash)
	})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("final revision check: %v", err)
	}
	raw, err := os.ReadFile(abs)
	if err != nil || string(raw) != external {
		t.Fatalf("external bytes were replaced: %q %v", raw, err)
	}
	temp, err := filepath.Glob(filepath.Join(v.Root(), ".collector-*.tmp"))
	if err != nil || len(temp) != 0 {
		t.Fatalf("prepared temp not removed: %v %v", temp, err)
	}
}

func TestDatabaseViewRevisionRejectsStaleMetadata(t *testing.T) {
	v, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, err := v.Create("", "Tasks", "page")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(v.Root(), "Rows"), 0o755); err != nil {
		t.Fatal(err)
	}
	p, err = v.PatchMeta(p.Path, map[string]string{"type": "database", "source": "Rows", "view": "table"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, next, err := v.SetViewChecked(p.Path, map[string]string{"view": "board"}, p.Hash)
	if err != nil || next.Hash == p.Hash {
		t.Fatalf("valid view update: %v %+v", err, next)
	}
	if _, _, err := v.SetViewChecked(p.Path, map[string]string{"view": "list"}, p.Hash); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale view revision was accepted: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(v.Root(), p.Path))
	if err != nil || !strings.Contains(string(raw), "view: board") {
		t.Fatalf("view was overwritten: %q %v", raw, err)
	}
}
