// Package server exposes the vault over a local HTTP API and serves the UI.
package server

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/justinkadima/collector/internal/config"
	"github.com/justinkadima/collector/internal/index"
	"github.com/justinkadima/collector/internal/vault"
)

type Server struct {
	store *config.Store
	web   fs.FS
	token string

	mu        sync.RWMutex // guards v, idx, watcher replacement
	v         *vault.Vault
	idx       *index.Index
	watcher   *fsnotify.Watcher
	watchDone chan struct{}

	mutationMu sync.Mutex             // serializes local mutations with watcher indexing
	observed   map[string]index.Stamp // last disk identity seen by this server (not shared SQLite)

	planMu    sync.Mutex
	linkPlans map[string]pendingLinkPlan

	subsMu sync.Mutex
	subs   map[chan []byte]struct{}

	httpSrv *http.Server
	ln      net.Listener
}

func New(store *config.Store, web fs.FS, token string) *Server {
	if token == "" {
		token = randomToken()
	}
	return &Server{
		store: store,
		web:   web,
		token: token,
		subs:  map[chan []byte]struct{}{},
	}
}

func randomToken() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

func (s *Server) Token() string { return s.token }

// Listen starts the HTTP server on a random localhost port and returns its URL.
func (s *Server) Listen(port int) (string, error) {
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return "", err
	}
	s.ln = ln
	s.httpSrv = &http.Server{Handler: s.routes(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := s.httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("http: %v", err)
		}
	}()
	return fmt.Sprintf("http://%s/?t=%s", ln.Addr().String(), s.token), nil
}

func (s *Server) Close() error {
	s.stopWatching()
	s.mu.Lock()
	if s.idx != nil {
		s.idx.Close()
		s.idx = nil
	}
	s.mu.Unlock()
	if s.httpSrv != nil {
		return s.httpSrv.Close()
	}
	return nil
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	auth := s.requireToken

	mux.HandleFunc("GET /api/bootstrap", auth(s.handleBootstrap))
	mux.HandleFunc("POST /api/workspace", auth(s.handleOpenWorkspace))
	mux.HandleFunc("POST /api/workspace/pick", auth(s.handlePickFolder))
	mux.HandleFunc("GET /api/tree", auth(s.handleTree))
	mux.HandleFunc("GET /api/page", auth(s.handleGetPage))
	mux.HandleFunc("PUT /api/page", auth(s.handleSavePage))
	mux.HandleFunc("POST /api/page", auth(s.handleCreate))
	mux.HandleFunc("POST /api/rename", auth(s.handleRename))
	mux.HandleFunc("POST /api/move", auth(s.handleMove))
	mux.HandleFunc("POST /api/delete", auth(s.handleDelete))
	mux.HandleFunc("GET /api/trash", auth(s.handleTrash))
	mux.HandleFunc("POST /api/trash/restore", auth(s.handleRestore))
	mux.HandleFunc("GET /api/db", auth(s.handleGetDB))
	mux.HandleFunc("POST /api/db", auth(s.handleSetView))
	mux.HandleFunc("POST /api/db/row", auth(s.handleAddRow))
	mux.HandleFunc("POST /api/prop", auth(s.handleSetProp))
	mux.HandleFunc("GET /api/search", auth(s.handleSearch))
	mux.HandleFunc("GET /api/pages", auth(s.handlePages))
	mux.HandleFunc("GET /api/agenda", auth(s.handleAgenda))
	mux.HandleFunc("GET /api/recent", auth(s.handleRecent))
	mux.HandleFunc("GET /api/backlinks", auth(s.handleBacklinks))
	mux.HandleFunc("GET /api/resolve", auth(s.handleResolve))
	mux.HandleFunc("GET /api/link-diagnostics", auth(s.handleLinkDiagnostics))
	mux.HandleFunc("POST /api/link-updates/apply", auth(s.handleApplyLinkUpdates))
	mux.HandleFunc("POST /api/link-updates/discard", auth(s.handleDiscardLinkUpdates))
	mux.HandleFunc("GET /api/events", auth(s.handleEvents))
	mux.HandleFunc("GET /api/config", auth(s.handleGetConfig))
	mux.HandleFunc("POST /api/config", auth(s.handleSetConfig))
	mux.HandleFunc("POST /api/reveal", auth(s.handleReveal))
	mux.HandleFunc("POST /api/open-external", auth(s.handleOpenExternal))
	mux.HandleFunc("POST /api/attach", auth(s.handleAttach))
	mux.HandleFunc("POST /api/upload", auth(s.handleUpload))
	mux.HandleFunc("POST /api/bookmark", auth(s.handleBookmark))
	mux.HandleFunc("POST /api/open-file", auth(s.handleOpenFile))
	mux.HandleFunc("POST /api/export", auth(s.handleExport))
	mux.HandleFunc("GET /files", auth(s.handleFile))

	fileServer := http.FileServer(http.FS(s.web))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		fileServer.ServeHTTP(w, r)
	})
	return withLogging(mux)
}

func withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/api/events" {
			log.Printf("%s %s", r.Method, r.URL.Path)
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) requireToken(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok := r.Header.Get("X-Collector-Token")
		if tok == "" {
			tok = r.URL.Query().Get("t")
		}
		if tok != s.token {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		// A browser tab must never edit a different workspace merely because
		// another tab switched the server. Serialize short mutations (and
		// workspace switches) with the watcher so a local write and its
		// index/SSE acknowledgement stay ordered. Long picker/upload/export
		// operations instead check the captured vault itself.
		if r.Method != http.MethodGet && shortMutation(r.URL.Path) {
			s.mutationMu.Lock()
			defer s.mutationMu.Unlock()
			if r.URL.Path != "/api/workspace" {
				s.mu.RLock()
				active := s.v
				s.mu.RUnlock()
				if !workspaceMatches(w, r, active) {
					return
				}
			}
		}
		next(w, r)
	}
}

func shortMutation(p string) bool {
	switch p {
	case "/api/workspace", "/api/page", "/api/rename", "/api/move", "/api/delete", "/api/trash/restore", "/api/db", "/api/db/row", "/api/prop", "/api/link-updates/apply", "/api/link-updates/discard":
		return true
	}
	return false
}

func workspaceMatches(w http.ResponseWriter, r *http.Request, v *vault.Vault) bool {
	raw := r.Header.Get("X-Collector-Workspace")
	var workspace string
	var err error
	if raw != "" {
		workspace, err = url.PathUnescape(raw)
	} else {
		workspace = r.URL.Query().Get("workspace")
	}
	if workspace == "" && err == nil {
		return true
	} // legacy API clients
	if err != nil || v == nil || workspace != v.Root() {
		writeJSON(w, http.StatusConflict, map[string]string{"code": "workspace_changed", "error": "Workspace changed in another window. Reopen the original workspace before saving."})
		return false
	}
	return true
}

// Every local mutation notifies other browser sessions directly. Only the
// originating client may ignore its message; independent fs writes have no origin.
func (s *Server) notifyFS(r *http.Request, v *vault.Vault, paths, subtrees []string) {
	s.broadcast(map[string]any{"type": "fs", "paths": paths, "subtrees": subtrees, "workspace": v.Root(), "origin": r.Header.Get("X-Collector-Client")})
}

// ---- workspace lifecycle ----

type bootstrapResp struct {
	Workspace        string            `json:"workspace"`
	NeedsWorkspace   bool              `json:"needsWorkspace"`
	Tree             *vault.Node       `json:"tree,omitempty"`
	RecentWorkspaces []string          `json:"recentWorkspaces"`
	RecentPages      []index.Hit       `json:"recentPages"`
	Icons            map[string]string `json:"icons,omitempty"`
	PageCount        int               `json:"pageCount"`
	Theme            string            `json:"theme"`
	SidebarWidth     int               `json:"sidebarWidth"`
}

func (s *Server) bootstrap() bootstrapResp {
	cfg := s.store.Get()
	out := bootstrapResp{
		RecentWorkspaces: cfg.Recent,
		Theme:            cfg.Theme,
		SidebarWidth:     cfg.SidebarWidth,
	}
	if out.RecentWorkspaces == nil {
		out.RecentWorkspaces = []string{}
	}
	s.mu.RLock()
	v, ix := s.v, s.idx
	s.mu.RUnlock()
	if v == nil || ix == nil {
		out.NeedsWorkspace = true
		return out
	}
	out.Workspace = v.Root()
	if tree, err := v.Tree(); err == nil {
		out.Tree = tree
	}
	if recent, err := ix.Recent(10); err == nil {
		out.RecentPages = recent
	}
	out.Icons = ix.Icons()
	if n, err := ix.Count(); err == nil {
		out.PageCount = n
	}
	return out
}

// OpenWorkspace points the app at a folder, building the index and watcher.
func (s *Server) OpenWorkspace(root string) (bootstrapResp, error) {
	root = expandPath(root)
	abs, err := filepath.Abs(root)
	if err != nil {
		return bootstrapResp{}, err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return bootstrapResp{}, fmt.Errorf("cannot open %s: %w", abs, err)
	}
	if !st.IsDir() {
		return bootstrapResp{}, fmt.Errorf("%s is not a folder", abs)
	}

	s.mu.Lock()
	if s.v != nil && s.v.Root() == abs && s.idx != nil {
		s.mu.Unlock()
		return s.bootstrap(), nil
	}
	v, err := vault.New(abs)
	if err != nil {
		s.mu.Unlock()
		return bootstrapResp{}, err
	}
	ix, err := index.Open(v.IndexPath())
	if err != nil {
		s.mu.Unlock()
		return bootstrapResp{}, err
	}
	pages, err := v.AllPages()
	if err == nil {
		err = ix.ReplaceAll(pages)
	}
	if err != nil {
		ix.Close()
		s.mu.Unlock()
		return bootstrapResp{}, err
	}
	// Prepare and validate the replacement first. A failed open must
	// leave the previous workspace and its watcher/index operational.
	s.stopWatchingLocked()
	if s.idx != nil {
		_ = s.idx.Close()
	}
	s.v, s.idx = v, ix
	s.observed = map[string]index.Stamp{}
	for _, p := range pages {
		s.observed[p.Path] = pageStamp(p)
	}
	s.startWatchingLocked(v)
	s.mu.Unlock()

	s.store.AddRecent(abs)
	return s.bootstrap(), nil
}

func expandPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return p
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}

// ---- fs watching ----

func (s *Server) startWatchingLocked(v *vault.Vault) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		log.Printf("watcher: %v", err)
		return
	}
	if err := addRecursive(w, v.Root()); err != nil {
		log.Printf("watch %s: %v", v.Root(), err)
	}
	done := make(chan struct{})
	s.watcher, s.watchDone = w, done
	go s.watchLoop(v, w, done)
}

func (s *Server) stopWatching() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopWatchingLocked()
}

func (s *Server) stopWatchingLocked() {
	if s.watchDone != nil {
		close(s.watchDone)
		s.watchDone = nil
	}
	if s.watcher != nil {
		s.watcher.Close()
		s.watcher = nil
	}
}

func addRecursive(w *fsnotify.Watcher, root string) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() {
			return nil
		}
		name := d.Name()
		if p != root && (strings.HasPrefix(name, ".") || ignoredDir(name)) {
			return filepath.SkipDir
		}
		return w.Add(p)
	})
}

func ignoredDir(name string) bool {
	switch name {
	case ".collector", ".not1", ".git", ".obsidian", ".trash", "node_modules", ".idea", ".vscode", "__pycache__":
		return true
	}
	return false
}

// watchLoop debounces filesystem events and refreshes the index. External
// edits (another editor, git checkout, Obsidian) show up without a restart.
func (s *Server) watchLoop(v *vault.Vault, w *fsnotify.Watcher, done chan struct{}) {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	pending := map[string]struct{}{}

	for {
		select {
		case <-done:
			return
		case ev, ok := <-w.Events:
			if !ok {
				return
			}
			if ev.Op&(fsnotify.Create|fsnotify.Rename) != 0 {
				if st, err := os.Lstat(ev.Name); err == nil && st.IsDir() && !ignoredDir(filepath.Base(ev.Name)) {
					_ = addRecursive(w, ev.Name)
				}
			}
			if rel, ok := v.RelOf(ev.Name); ok {
				if strings.HasPrefix(rel, "../") {
					continue
				}
				if parts := strings.Split(rel, "/"); len(parts) > 0 && strings.HasPrefix(parts[0], ".") {
					continue
				}
				pending[rel] = struct{}{}
			}
		case err, ok := <-w.Errors:
			if !ok {
				return
			}
			log.Printf("watcher: %v", err)
			// Lost events may include entire directory moves. Re-register
			// current watches and reconcile the real tree at the next tick.
			if err == fsnotify.ErrEventOverflow {
				_ = addRecursive(w, v.Root())
				pending[""] = struct{}{}
			}
		case <-ticker.C:
			if len(pending) == 0 {
				continue
			}
			rels := make([]string, 0, len(pending))
			for r := range pending {
				rels = append(rels, r)
			}
			pending = map[string]struct{}{}
			s.applyExternalChanges(v, rels)
		}
	}
}

// A directory event can be the only notification of an entire populated
// subtree arriving, disappearing or being recreated. Reconcile exact page
// identities, not just its name or an elapsed-time own-write marker.
func pageStamp(p vault.Page) index.Stamp {
	return index.Stamp{Hash: p.Hash, ModTime: p.ModTime, Size: p.Size}
}

func (s *Server) applyExternalChanges(v *vault.Vault, rels []string) {
	s.mutationMu.Lock()
	defer s.mutationMu.Unlock()
	sort.Strings(rels)
	changed, touched := map[string]bool{}, map[string]bool{}
	var reconciled []string
	s.mu.Lock()
	ix := s.idx
	if ix == nil || s.v != v {
		s.mu.Unlock()
		return
	}
	for _, rel := range rels {
		if rel == "." {
			rel = ""
		}
		if hiddenRel(rel) {
			continue
		}
		covered := false
		for _, root := range reconciled {
			if root == "" || rel == root || strings.HasPrefix(rel, root+"/") {
				covered = true
				break
			}
		}
		if covered {
			continue
		}
		pages, directory, err := v.WatchPages(rel)
		if err != nil {
			log.Printf("watch read %q: %v", rel, err)
			continue
		}
		stamps, err := ix.StampsUnder(rel)
		if err != nil {
			log.Printf("watch index %q: %v", rel, err)
			continue
		}
		var upserts, touches []vault.Page
		var removals []string
		// SQLite is shared with other Collector/MCP processes, which may
		// have updated it before our watcher sees the event. Compare the
		// notification against this server's own last-seen disk identities.
		if s.observed == nil {
			s.observed = map[string]index.Stamp{}
		}
		prior := map[string]index.Stamp{}
		if _, exact := s.observed[rel]; directory || len(pages) == 0 || !exact {
			for name, stamp := range s.observed {
				if rel == "" || name == rel || strings.HasPrefix(name, rel+"/") {
					prior[name] = stamp
				}
			}
		} else if old, ok := s.observed[rel]; ok {
			prior[rel] = old
		}
		var observedChanged, observedTouched []string
		for _, p := range pages {
			old, ok := stamps[p.Path]
			delete(stamps, p.Path)
			before, seen := prior[p.Path]
			delete(prior, p.Path)
			if !seen || before.Hash != p.Hash {
				observedChanged = append(observedChanged, p.Path)
			} else if before.ModTime != p.ModTime || before.Size != p.Size {
				observedTouched = append(observedTouched, p.Path)
			}
			// Local writes directly notify other windows after indexing; only
			// exact indexed content identity can suppress this duplicate event.
			if ok && old.Hash != "" && old.Hash == p.Hash {
				if old.ModTime != p.ModTime || old.Size != p.Size {
					touches = append(touches, p)
				}
				continue
			}
			upserts = append(upserts, p)
		}
		for path := range stamps {
			removals = append(removals, path)
		}
		if len(upserts)+len(touches)+len(removals) > 0 {
			if err := ix.ApplyWatchChanges(upserts, removals, touches); err != nil {
				log.Printf("watch update %q: %v", rel, err)
				continue
			}
		}
		for _, p := range pages {
			s.observed[p.Path] = pageStamp(p)
		}
		for name := range prior {
			delete(s.observed, name)
			changed[name] = true
		}
		for _, name := range observedChanged {
			changed[name] = true
		}
		for _, name := range observedTouched {
			touched[name] = true
		}

		if directory || len(removals) > 0 || len(pages) == 0 {
			reconciled = append(reconciled, rel)
		}
		// A tree/asset-only notification must never be mistaken for a
		// changed open page. Folder recreation is always announced;
		// exact deleted descendants were announced above.
		if directory || (len(pages) == 0 && len(removals) == 0 &&
			!strings.EqualFold(filepath.Ext(rel), ".md")) {
			changed[rel] = true
		}
	}
	s.mu.Unlock()
	keys := func(m map[string]bool) []string {
		out := make([]string, 0, len(m))
		for k := range m {
			out = append(out, k)
		}
		sort.Strings(out)
		return out
	}
	if len(changed) > 0 {
		s.broadcast(map[string]any{"type": "fs", "paths": keys(changed), "workspace": v.Root()})
	}
	if len(touched) > 0 {
		s.broadcast(map[string]any{"type": "touch", "paths": keys(touched), "workspace": v.Root()})
	}
}

// hiddenRel reports paths nobody edits: dotfiles and the temp files a write
// leaves behind. They are not pages and never worth announcing.
func hiddenRel(rel string) bool {
	for _, part := range strings.Split(rel, "/") {
		if strings.HasPrefix(part, ".") || ignoredDir(part) {
			return true
		}
	}
	return false
}

// ---- SSE ----

func (s *Server) broadcast(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	s.subsMu.Lock()
	defer s.subsMu.Unlock()
	for ch := range s.subs {
		select {
		case ch <- b:
		default:
			// A slow client needs a verified refresh, not silently dropped
			// events (which could leave a stale Saved indicator indefinitely).
			for len(ch) > 0 {
				select {
				case <-ch:
				default:
				}
			}
			select {
			case ch <- []byte(`{"type":"resync"}`):
			default:
			}
		}
	}
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")

	ch := make(chan []byte, 16)
	s.subsMu.Lock()
	s.subs[ch] = struct{}{}
	s.subsMu.Unlock()
	defer func() {
		s.subsMu.Lock()
		delete(s.subs, ch)
		s.subsMu.Unlock()
	}()

	fmt.Fprint(w, ": connected\n\n")
	fl.Flush()

	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case msg := <-ch:
			if _, err := fmt.Fprintf(w, "data: %s\n\n", msg); err != nil {
				return
			}
			fl.Flush()
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			fl.Flush()
		}
	}
}

// ---- files & native helpers ----

func (s *Server) handleFile(w http.ResponseWriter, r *http.Request) {
	rel := r.URL.Query().Get("path")
	s.mu.RLock()
	v := s.v
	s.mu.RUnlock()
	if v == nil {
		http.NotFound(w, r)
		return
	}
	if !workspaceMatches(w, r, v) {
		return
	}
	abs, err := v.FilePath(rel)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	if mt := mimeForExt(strings.ToLower(filepath.Ext(abs))); mt != "application/octet-stream" {
		w.Header().Set("Content-Type", mt)
	}
	http.ServeFile(w, r, abs)
}

func (s *Server) handlePickFolder(w http.ResponseWriter, r *http.Request) {
	p, cancelled, err := pickFolder()
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": p, "cancelled": cancelled})
}

func pickFolder() (string, bool, error) {
	switch runtime.GOOS {
	case "darwin":
		out, err := exec.Command("osascript", "-e",
			`POSIX path of (choose folder with prompt "Choose a folder to open as a collector workspace")`).Output()
		if err != nil {
			return "", true, nil // user cancelled
		}
		return strings.TrimRight(strings.TrimSpace(string(out)), "/"), false, nil
	case "linux":
		if _, err := exec.LookPath("zenity"); err == nil {
			out, err := exec.Command("zenity", "--file-selection", "--directory").Output()
			if err != nil {
				return "", true, nil
			}
			return strings.TrimSpace(string(out)), false, nil
		}
	}
	return "", false, fmt.Errorf("no native folder picker on %s; type a path instead", runtime.GOOS)
}

func (s *Server) handleReveal(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path string `json:"path"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	s.mu.RLock()
	v := s.v
	s.mu.RUnlock()
	if v == nil {
		writeErr(w, vault.ErrNotFound)
		return
	}
	abs := v.Root()
	if in.Path != "" {
		if p, err := v.FilePath(in.Path); err == nil {
			abs = p
		}
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", "-R", abs)
	case "windows":
		cmd = exec.Command("explorer", "/select,", abs)
	default:
		cmd = exec.Command("xdg-open", filepath.Dir(abs))
	}
	if err := cmd.Start(); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleOpenExternal(w http.ResponseWriter, r *http.Request) {
	var in struct {
		URL string `json:"url"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	u := strings.TrimSpace(in.URL)
	ok := strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") ||
		strings.HasPrefix(u, "mailto:") || strings.HasPrefix(u, "x-apple.")
	if !ok {
		writeErr(w, fmt.Errorf("refusing to open %q", u))
		return
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", u)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	default:
		cmd = exec.Command("xdg-open", u)
	}
	if err := cmd.Start(); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---- small helpers ----

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	code := "error"
	switch {
	case errors.Is(err, vault.ErrNotFound):
		status, code = http.StatusNotFound, "not_found"
	case errors.Is(err, vault.ErrConflict):
		status, code = http.StatusConflict, "conflict"
	case errors.Is(err, vault.ErrInvalid):
		status, code = http.StatusBadRequest, "invalid"
	}
	writeJSON(w, status, map[string]string{"error": err.Error(), "code": code})
}

func readJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 32<<20))
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("bad request body: %w", err)
	}
	return nil
}

// cleanRel normalises a client-supplied vault path.
func cleanRel(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	p = strings.TrimPrefix(path.Clean("/"+p), "/")
	if p == "." {
		return ""
	}
	return p
}
