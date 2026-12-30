package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/justinkadima/collector/internal/index"
	"github.com/justinkadima/collector/internal/vault"
)

// testServer is a server with a vault, an index and one subscriber, which is
// everything applyExternalChanges touches.
func testServer(t *testing.T) (*Server, *vault.Vault, chan []byte) {
	t.Helper()
	dir := t.TempDir()
	v, err := vault.New(dir)
	if err != nil {
		t.Fatalf("vault.New: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".collector"), 0o755); err != nil {
		t.Fatal(err)
	}
	ix, err := index.Open(v.IndexPath())
	if err != nil {
		t.Fatalf("index.Open: %v", err)
	}
	t.Cleanup(func() { _ = ix.Close() })
	s := &Server{
		v:    v,
		idx:  ix,
		subs: map[chan []byte]struct{}{},
	}
	ch := make(chan []byte, 8)
	s.subs[ch] = struct{}{}
	return s, v, ch
}

// next returns the next broadcast, or the empty string if there was none.
func next(t *testing.T, ch chan []byte) (string, string) {
	t.Helper()
	select {
	case raw := <-ch:
		var msg struct {
			Type  string   `json:"type"`
			Paths []string `json:"paths"`
		}
		if err := json.Unmarshal(raw, &msg); err != nil {
			t.Fatalf("broadcast %s: %v", raw, err)
		}
		if len(msg.Paths) != 1 || msg.Paths[0] != "Home.md" {
			t.Fatalf("paths = %v", msg.Paths)
		}
		return msg.Type, string(raw)
	default:
		return "", ""
	}
}

func writeFile(t *testing.T, v *vault.Vault, rel, content string) {
	t.Helper()
	abs, err := v.Abs(rel)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A file rewritten with the bytes it already had — which is what a sync client
// does — is a touch: the stamp moves and the page does not.
func TestSameBytesIsATouch(t *testing.T) {
	s, v, ch := testServer(t)
	p, err := v.Write(vault.WriteInput{Path: "Home.md", Title: "Home", Body: "Hello.\n"})
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := s.idx.Upsert(p); err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	s.observed = map[string]index.Stamp{p.Path: pageStamp(p)}
	abs, _ := v.Abs("Home.md")
	raw, err := os.ReadFile(abs)
	if err != nil {
		t.Fatal(err)
	}
	// Same bytes, new stamp: the sync client's habit.
	st, _ := os.Stat(abs)
	if err := os.WriteFile(abs, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(abs, st.ModTime().Add(1e9), st.ModTime().Add(1e9))

	s.applyExternalChanges(v, []string{"Home.md"})
	if kind, _ := next(t, ch); kind != "touch" {
		t.Fatalf("same bytes: got %q, want a touch", kind)
	}

	// Different bytes are news.
	writeFile(t, v, "Home.md", "# Home\n\nHello again.\n")
	s.applyExternalChanges(v, []string{"Home.md"})
	if kind, raw := next(t, ch); kind != "fs" {
		t.Fatalf("new bytes: got %q (%s), want fs", kind, raw)
	}
}

// Our own write must not come back as somebody else's: no message at all.
func TestOwnWriteIsQuiet(t *testing.T) {
	s, v, ch := testServer(t)
	p, err := v.Write(vault.WriteInput{Path: "Home.md", Title: "Home", Body: "Mine.\n"})
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := s.idx.Upsert(p); err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	s.observed = map[string]index.Stamp{p.Path: pageStamp(p)}
	s.applyExternalChanges(v, []string{"Home.md"})
	if kind, raw := next(t, ch); kind != "" {
		t.Fatalf("own write: got %q (%s), want silence", kind, raw)
	}

	// Another writer putting *different* bytes back in the same moment is news.
	writeFile(t, v, "Home.md", "# Home\n\nSomeone else.\n")
	s.applyExternalChanges(v, []string{"Home.md"})
	if kind, raw := next(t, ch); kind != "fs" {
		t.Fatalf("someone else: got %q (%s), want fs", kind, raw)
	}
}

// Dotfiles and the temp files a write leaves behind are not pages.
func TestHiddenPathsAreIgnored(t *testing.T) {
	for _, rel := range []string{".DS_Store", "Notes/.hidden.md", ".collector/index.db", "Notes/.collector-123.tmp"} {
		if !hiddenRel(rel) {
			t.Errorf("%q should be ignored", rel)
		}
	}
	for _, rel := range []string{"Home.md", "Notes/Deep.md", "Tasks/Claw Machine.md"} {
		if hiddenRel(rel) {
			t.Errorf("%q should not be ignored", rel)
		}
	}
}

// A coalesced root event is all fsnotify may deliver for a populated directory
// arriving or leaving by rename. No child events are assumed here.
func TestDirectoryRootOnlyReconcilesIndex(t *testing.T) {
	s, v, ch := testServer(t)
	writeFile(t, v, "Home.md", "[[Incoming]]\n")
	if err := os.MkdirAll(filepath.Join(v.Root(), "Workshops"), 0755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, v, "Workshops/Keep.md", "unchangedtoken")
	s.reindexAll(v, s.idx)
	s.observed, _ = s.idx.StampsUnder("")
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(outside, "Work", "Deep"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "Work", "Deep", "Incoming.md"), []byte("incomingtoken\n\n```events\n2027-01-02 10:00 Imported event\n```\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(outside, "Work"), filepath.Join(v.Root(), "Work")); err != nil {
		t.Fatal(err)
	}
	s.applyExternalChanges(v, []string{"Work"})
	hits, err := s.idx.Search("incomingtoken", 10)
	if err != nil || len(hits) != 1 || hits[0].Path != "Work/Deep/Incoming.md" {
		t.Fatalf("missing moved-in page: %v %v", hits, err)
	}
	refs, err := s.idx.Backlinks("Work/Deep/Incoming.md", "Incoming")
	if err != nil || len(refs) != 1 || refs[0].Path != "Home.md" {
		t.Fatalf("missing backlink: %v %v", refs, err)
	}
	events, err := s.idx.Events("2027-01-02", "2027-01-02")
	if err != nil || len(events) != 1 || events[0].Path != "Work/Deep/Incoming.md" {
		t.Fatalf("missing event: %v %v", events, err)
	}
	<-ch
	if err := os.Rename(filepath.Join(v.Root(), "Work"), filepath.Join(outside, "Work")); err != nil {
		t.Fatal(err)
	}
	s.applyExternalChanges(v, []string{"Work"})
	hits, _ = s.idx.Search("incomingtoken", 10)
	if len(hits) != 0 {
		t.Fatalf("stale moved-out page: %v", hits)
	}
	events, _ = s.idx.Events("2027-01-02", "2027-01-02")
	if len(events) != 0 {
		t.Fatalf("stale moved-out events: %v", events)
	}
	if _, ok, _ := s.idx.Stamp("Workshops/Keep.md"); !ok {
		t.Fatal("prefix sibling was removed")
	}
	select {
	case raw := <-ch:
		var msg struct{ Paths []string }
		if err := json.Unmarshal(raw, &msg); err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(msg.Paths, "Work/Deep/Incoming.md") {
			t.Fatal("open removed page was not notified", msg.Paths)
		}
	default:
		t.Fatal("no removal notice")
	}
	// Recreating the just-deleted folder must not be suppressed by a
	// millisecond-level recent-write marker.
	if err := os.Mkdir(filepath.Join(v.Root(), "Work"), 0755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, v, "Work/Recreated.md", "recreatedtoken")
	s.applyExternalChanges(v, []string{"Work"})
	hits, _ = s.idx.Search("recreatedtoken", 10)
	if len(hits) != 1 {
		t.Fatalf("recent marker hid recreated folder: %v", hits)
	}
}

func TestSharedIndexCannotHideExternalChange(t *testing.T) {
	s, v, ch := testServer(t)
	p, err := v.Write(vault.WriteInput{Path: "Home.md", Title: "Home", Body: "Original"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.idx.Upsert(p); err != nil {
		t.Fatal(err)
	}
	s.observed = map[string]index.Stamp{p.Path: pageStamp(p)}
	// Model a separate MCP process that writes and updates the shared
	// SQLite index before this server processes the watcher notification.
	p, err = v.Write(vault.WriteInput{Path: p.Path, Title: p.Title, Body: "MCP change", ExpectRevision: p.Hash, RequireExisting: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.idx.Upsert(p); err != nil {
		t.Fatal(err)
	}
	s.applyExternalChanges(v, []string{p.Path})
	if kind, _ := next(t, ch); kind != "fs" {
		t.Fatalf("shared index concealed changed bytes: %q", kind)
	}
}

func TestSlowSubscriberGetsResyncInsteadOfDroppedEvents(t *testing.T) {
	s, _, ch := testServer(t)
	for i := 0; i < cap(ch)+1; i++ {
		s.broadcast(map[string]any{"type": "fs", "paths": []string{"Home.md"}})
	}
	select {
	case raw := <-ch:
		var msg struct{ Type string }
		if err := json.Unmarshal(raw, &msg); err != nil {
			t.Fatal(err)
		}
		if msg.Type != "resync" {
			t.Fatalf("slow subscriber got %s instead of resync", raw)
		}
	default:
		t.Fatal("missing resync")
	}
}

// Exercise the native fsnotify backend (inotify on Linux, kqueue
// behavior on macOS, and ReadDirectoryChangesW on Windows when run there).
func TestNativeWatcherPopulatedDirectory(t *testing.T) {
	s, v, _ := testServer(t)
	s.observed = map[string]index.Stamp{}
	s.mu.Lock()
	s.startWatchingLocked(v)
	s.mu.Unlock()
	t.Cleanup(s.stopWatching)
	waitFor := func(query string, n int) {
		t.Helper()
		deadline := time.Now().Add(6 * time.Second)
		for time.Now().Before(deadline) {
			hits, err := s.idx.Search(query, 10)
			if err == nil && len(hits) == n {
				return
			}
			time.Sleep(40 * time.Millisecond)
		}
		hits, err := s.idx.Search(query, 10)
		t.Fatalf("native watcher search %q expected %d, got %v %v", query, n, hits, err)
	}
	outside := t.TempDir()
	dir := filepath.Join(outside, "Native")
	if err := os.MkdirAll(filepath.Join(dir, "Deep"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Deep", "Arrived.md"), []byte("nativewatchtoken"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir, filepath.Join(v.Root(), "Native")); err != nil {
		t.Fatal(err)
	}
	waitFor("nativewatchtoken", 1)
	if err := os.Rename(filepath.Join(v.Root(), "Native"), dir); err != nil {
		t.Fatal(err)
	}
	waitFor("nativewatchtoken", 0)
	if err := os.Mkdir(filepath.Join(v.Root(), "Native"), 0755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, v, "Native/New.md", "recreatednativewatchtoken")
	waitFor("recreatednativewatchtoken", 1)
}

func TestFailedWorkspaceOpenKeepsOriginalIndex(t *testing.T) {
	s, v, _ := testServer(t)
	writeFile(t, v, "Home.md", "originalworkspacetoken")
	s.reindexAll(v, s.idx)
	old := s.idx
	bad := t.TempDir()
	// A regular file at the metadata location makes index initialization
	// fail even for an owner with elevated filesystem permissions.
	if err := os.WriteFile(filepath.Join(bad, ".collector"), []byte("not a directory"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.OpenWorkspace(bad); err == nil {
		t.Fatal("unsafe new workspace opened")
	}
	if s.idx != old || s.v != v {
		t.Fatal("failed open replaced active workspace")
	}
	hits, err := s.idx.Search("originalworkspacetoken", 10)
	if err != nil || len(hits) != 1 {
		t.Fatal(hits, err)
	}
}
