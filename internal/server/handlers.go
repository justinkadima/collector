package server

import (
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/justinkadima/collector/internal/config"
	"github.com/justinkadima/collector/internal/index"
	"github.com/justinkadima/collector/internal/vault"
)

func (s *Server) handleBootstrap(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.bootstrap())
}

func (s *Server) handleOpenWorkspace(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path string `json:"path"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if strings.TrimSpace(in.Path) == "" {
		writeErr(w, vault.ErrInvalid)
		return
	}
	out, err := s.OpenWorkspace(in.Path)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error(), "code": "open_failed"})
		return
	}
	s.broadcast(map[string]any{"type": "workspace", "workspace": out.Workspace, "origin": r.Header.Get("X-Collector-Client")})
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleTree(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	v, ix := s.v, s.idx
	s.mu.RUnlock()
	if !workspaceMatches(w, r, v) {
		return
	}
	if v == nil {
		writeJSON(w, http.StatusOK, map[string]any{"tree": nil})
		return
	}
	tree, err := v.Tree()
	if err != nil {
		writeErr(w, err)
		return
	}
	out := map[string]any{"tree": tree}
	if ix != nil {
		// Icons travel with the tree so a rename or a new page never leaves a
		// stale glyph behind.
		out["icons"] = ix.Icons()
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleGetPage(w http.ResponseWriter, r *http.Request) {
	rel := cleanRel(r.URL.Query().Get("path"))
	s.mu.RLock()
	v, ix := s.v, s.idx
	s.mu.RUnlock()
	if !workspaceMatches(w, r, v) {
		return
	}
	if v == nil {
		writeErr(w, vault.ErrNotFound)
		return
	}
	p, err := v.Read(rel)
	if err != nil {
		writeErr(w, err)
		return
	}
	out := map[string]any{"page": p, "backlinks": []index.LinkRef{}}
	if ix != nil {
		if refs, err := ix.Backlinks(p.Path, p.Title); err == nil && refs != nil {
			out["backlinks"] = refs
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleSavePage(w http.ResponseWriter, r *http.Request) {
	var in vault.WriteInput
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	in.Path = cleanRel(in.Path)
	s.mu.Lock()
	v, ix := s.v, s.idx
	s.mu.Unlock()
	if !workspaceMatches(w, r, v) {
		return
	}
	if v == nil {
		writeErr(w, vault.ErrNotFound)
		return
	}
	old := in.Path
	snapshot := s.beforeRelocation(v, old, in.PreviewLinks && in.WillRename())
	p, err := v.Write(in)
	if err != nil {
		writeErr(w, err)
		return
	}
	if ix != nil {
		if old != p.Path {
			_ = ix.Remove(old)
		}
		_ = ix.Upsert(p)
	}
	var moves []vault.Relocation
	var warning string
	if old != p.Path {
		moves = append(moves, vault.Relocation{From: old, To: p.Path})
		companion, moved, updated, err := v.SyncDBSourceRelocation(old, p.Path, p.Hash)
		if moved {
			moves = append(moves, companion)
		}
		if err != nil {
			warning = "Database source change incomplete: " + err.Error()
		}
		// Use the exact guarded metadata-write acknowledgement, never a later
		// reread that could accidentally adopt an independent writer's hash.
		if updated.Path != "" && err == nil {
			p = updated
		}
		if ix != nil {
			if moved {
				s.reindexAll(v, ix)
			} else if updated.Path != "" && err == nil {
				_ = ix.Upsert(p)
			}
		}
	}
	paths := []string{p.Path}
	if old != p.Path {
		paths = append(paths, old)
	}
	var subtrees []string
	for _, move := range moves {
		if move.Directory {
			subtrees = append(subtrees, move.From)
		}
	}
	s.notifyFS(r, v, paths, subtrees)
	out := map[string]any{"page": p, "renamed": old != p.Path, "prevPath": old, "backlinks": s.backlinks(p)}
	if warning != "" {
		out["linkWarning"] = warning
	}
	s.addRelocationPreview(out, v, snapshot, moves, p.Path)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) backlinks(p vault.Page) []index.LinkRef {
	s.mu.RLock()
	ix := s.idx
	s.mu.RUnlock()
	if ix == nil {
		return []index.LinkRef{}
	}
	refs, err := ix.Backlinks(p.Path, p.Title)
	if err != nil || refs == nil {
		return []index.LinkRef{}
	}
	return refs
}

func (s *Server) handleCreate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Dir   string `json:"dir"`
		Title string `json:"title"`
		Kind  string `json:"kind"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	s.mu.Lock()
	v, ix := s.v, s.idx
	s.mu.Unlock()
	if !workspaceMatches(w, r, v) {
		return
	}
	if v == nil {
		writeErr(w, vault.ErrNotFound)
		return
	}
	p, err := v.Create(cleanRel(in.Dir), in.Title, in.Kind)
	if err != nil {
		writeErr(w, err)
		return
	}
	if in.Kind == "database" {
		// A database page looks at the folder that shares its name, so the
		// page and its rows sit side by side in the tree.
		src := strings.TrimSuffix(path.Base(p.Path), ".md")
		p, err = v.PatchMeta(p.Path, map[string]string{
			"type":           "database",
			"source":         src,
			"fields":         "status:select, due:date",
			"options-status": "todo, doing, done",
			"view":           "table",
			"sort":           "",
			"filter":         "",
		}, nil)
		if err != nil {
			writeErr(w, err)
			return
		}
	}
	if ix != nil && in.Kind != "folder" {
		_ = ix.Upsert(p)
	}
	s.notifyFS(r, v, []string{p.Path}, nil)
	writeJSON(w, http.StatusOK, map[string]any{"page": p})
}

func (s *Server) handleRename(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path         string `json:"path"`
		Name         string `json:"name"`
		PreviewLinks bool   `json:"previewLinks"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	rel := cleanRel(in.Path)
	s.mu.RLock()
	v, ix := s.v, s.idx
	s.mu.RUnlock()
	if !workspaceMatches(w, r, v) {
		return
	}
	if v == nil {
		writeErr(w, vault.ErrNotFound)
		return
	}
	isDir := false
	if abs, err := v.Abs(rel); err == nil {
		if st, err := os.Lstat(abs); err == nil {
			isDir = st.IsDir()
		}
	}
	snapshot := s.beforeRelocation(v, rel, in.PreviewLinks)
	p, err := v.Rename(rel, in.Name)
	if err != nil {
		writeErr(w, err)
		return
	}
	var moves []vault.Relocation
	var warning string
	if rel != p.Path {
		moves = append(moves, vault.Relocation{From: rel, To: p.Path, Directory: isDir})
		if !isDir {
			companion, moved, updated, err := v.SyncDBSourceRelocation(rel, p.Path, p.Hash)
			if moved {
				moves = append(moves, companion)
			}
			if err != nil {
				warning = err.Error()
			}
			if updated.Path != "" && err == nil {
				p = updated
			}
		}
	}
	if ix != nil {
		if isDir || len(moves) > 1 {
			s.reindexAll(v, ix)
		} else {
			_ = ix.Remove(rel)
			_ = ix.Upsert(p)
		}
	}
	var subtrees []string
	for _, move := range moves {
		if move.Directory {
			subtrees = append(subtrees, move.From)
		}
	}
	s.notifyFS(r, v, []string{rel, p.Path}, subtrees)
	out := map[string]any{"page": p, "isDir": isDir, "prevPath": rel, "moves": moves}
	if warning != "" {
		out["linkWarning"] = warning
	}
	s.addRelocationPreview(out, v, snapshot, moves, p.Path)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleMove(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path         string `json:"path"`
		Dir          string `json:"dir"`
		PreviewLinks bool   `json:"previewLinks"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	rel := cleanRel(in.Path)
	s.mu.RLock()
	v, ix := s.v, s.idx
	s.mu.RUnlock()
	if !workspaceMatches(w, r, v) {
		return
	}
	if v == nil {
		writeErr(w, vault.ErrNotFound)
		return
	}
	isDir := false
	if abs, err := v.Abs(rel); err == nil {
		if st, err := os.Lstat(abs); err == nil {
			isDir = st.IsDir()
		}
	}
	snapshot := s.beforeRelocation(v, rel, in.PreviewLinks)
	p, err := v.Move(rel, cleanRel(in.Dir))
	if err != nil {
		writeErr(w, err)
		return
	}
	var moves []vault.Relocation
	if rel != p.Path {
		moves = append(moves, vault.Relocation{From: rel, To: p.Path, Directory: isDir})
	}
	if ix != nil {
		if isDir {
			s.reindexAll(v, ix)
		} else {
			_ = ix.Remove(rel)
			_ = ix.Upsert(p)
		}
	}
	var subtrees []string
	for _, move := range moves {
		if move.Directory {
			subtrees = append(subtrees, move.From)
		}
	}
	s.notifyFS(r, v, []string{rel, p.Path}, subtrees)
	out := map[string]any{"page": p, "isDir": isDir, "prevPath": rel, "moves": moves}
	s.addRelocationPreview(out, v, snapshot, moves, p.Path)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path string `json:"path"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	rel := in.Path
	if rel == "" {
		writeErr(w, vault.ErrInvalid)
		return
	}
	s.mu.Lock()
	v, ix := s.v, s.idx
	s.mu.Unlock()
	if !workspaceMatches(w, r, v) {
		return
	}
	if v == nil {
		writeErr(w, vault.ErrNotFound)
		return
	}
	isDir := false
	if abs, err := v.Abs(rel); err == nil {
		if st, err := os.Stat(abs); err == nil {
			isDir = st.IsDir()
		}
	}
	if err := v.Delete(rel); err != nil {
		writeErr(w, err)
		return
	}
	if ix != nil {
		if isDir {
			s.reindexAll(v, ix)
		} else {
			_ = ix.Remove(rel)
		}
	}
	var subtrees []string
	if isDir {
		subtrees = []string{rel}
	}
	s.notifyFS(r, v, []string{rel}, subtrees)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "isDir": isDir})
}

func (s *Server) handleTrash(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.v == nil {
		writeErr(w, vault.ErrNotFound)
		return
	}
	entries, err := s.v.Trash()
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries, "workspace": s.v.Root()})
}

func (s *Server) handleRestore(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID        string `json:"id"`
		Target    string `json:"target"`
		Workspace string `json:"workspace"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	// Keep this operation and its index update bound to the listed workspace.
	s.mu.RLock()
	v, ix := s.v, s.idx
	if v == nil {
		s.mu.RUnlock()
		writeErr(w, vault.ErrNotFound)
		return
	}
	if in.Workspace != v.Root() {
		s.mu.RUnlock()
		writeJSON(w, http.StatusConflict, map[string]string{"code": "workspace_changed", "error": "Workspace changed; reopen Trash."})
		return
	}
	entry, err := v.Restore(in.ID, in.Target)
	if err != nil {
		s.mu.RUnlock()
		writeErr(w, err)
		return
	}
	out := map[string]any{"entry": entry}
	if ix != nil {
		pages, err := v.AllPages()
		if err == nil {
			err = ix.ReplaceAll(pages)
		}
		if err != nil {
			// The filesystem move succeeded. Never report a failed restore
			// that might encourage a second attempt on a now-missing ID.
			out["indexWarning"] = "Restored on disk; search index refresh failed. Reopen the workspace or run offline reindex."
		}
	}
	s.mu.RUnlock()
	s.notifyFS(r, v, []string{entry.Path}, nil)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) reindexAll(v *vault.Vault, ix *index.Index) {
	pages, err := v.AllPages()
	if err != nil {
		return
	}
	_ = ix.ReplaceAll(pages)
}

// handlePages backs the [[ link picker: a flat, recency-ordered page list.
func (s *Server) handlePages(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	s.mu.RLock()
	ix := s.idx
	s.mu.RUnlock()
	if ix == nil {
		writeJSON(w, http.StatusOK, map[string]any{"pages": []index.PageRef{}})
		return
	}
	pages, err := ix.PageRefs(r.URL.Query().Get("q"), limit)
	if err != nil {
		writeErr(w, err)
		return
	}
	if pages == nil {
		pages = []index.PageRef{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"pages": pages})
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	s.mu.RLock()
	ix := s.idx
	s.mu.RUnlock()
	if ix == nil {
		writeJSON(w, http.StatusOK, map[string]any{"results": []index.Hit{}})
		return
	}
	hits, err := ix.Search(q, limit)
	if err != nil {
		writeErr(w, err)
		return
	}
	if hits == nil {
		hits = []index.Hit{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": hits})
}

func (s *Server) handleRecent(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	ix := s.idx
	s.mu.RUnlock()
	if ix == nil {
		writeJSON(w, http.StatusOK, map[string]any{"results": []index.Hit{}})
		return
	}
	hits, err := ix.Recent(20)
	if err != nil {
		writeErr(w, err)
		return
	}
	if hits == nil {
		hits = []index.Hit{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": hits})
}

func (s *Server) handleBacklinks(w http.ResponseWriter, r *http.Request) {
	rel := cleanRel(r.URL.Query().Get("path"))
	s.mu.RLock()
	v, ix := s.v, s.idx
	s.mu.RUnlock()
	if !workspaceMatches(w, r, v) {
		return
	}
	if v == nil || ix == nil {
		writeJSON(w, http.StatusOK, map[string]any{"backlinks": []index.LinkRef{}})
		return
	}
	title := strings.TrimSuffix(path.Base(rel), ".md")
	refs, err := ix.Backlinks(rel, title)
	if err != nil {
		writeErr(w, err)
		return
	}
	if refs == nil {
		refs = []index.LinkRef{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"backlinks": refs})
}

func (s *Server) handleResolve(w http.ResponseWriter, r *http.Request) {
	target := r.URL.Query().Get("target")
	s.mu.RLock()
	v := s.v
	s.mu.RUnlock()
	if !workspaceMatches(w, r, v) {
		return
	}
	if v == nil {
		writeJSON(w, http.StatusOK, map[string]any{"found": false, "status": "missing"})
		return
	}
	pages, err := v.LinkPages()
	if err != nil {
		writeErr(w, err)
		return
	}
	res := vault.NewLinkResolver(pages).Wiki(target)
	writeJSON(w, http.StatusOK, map[string]any{"found": res.Status == "resolved", "path": res.Path, "status": res.Status, "candidates": res.Candidates, "workspace": v.Root()})
}

func (s *Server) handleLinkDiagnostics(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	v := s.v
	s.mu.RUnlock()
	if !workspaceMatches(w, r, v) {
		return
	}
	if v == nil {
		writeErr(w, vault.ErrNotFound)
		return
	}
	issues, err := v.Diagnostics()
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"workspace": v.Root(), "diagnostics": issues})
}

func (s *Server) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	cfg := s.store.Get()
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handleSetConfig(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Theme        *string `json:"theme"`
		SidebarWidth *int    `json:"sidebarWidth"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	s.store.Set(func(c *config.Config) {
		if in.Theme != nil && (*in.Theme == "light" || *in.Theme == "dark") {
			c.Theme = *in.Theme
		}
		if in.SidebarWidth != nil && *in.SidebarWidth >= 180 && *in.SidebarWidth <= 520 {
			c.SidebarWidth = *in.SidebarWidth
		}
	})
	writeJSON(w, http.StatusOK, s.store.Get())
}

// ------------------------------------------------------------- databases

// handleAgenda is the calendar's one read: every event in the vault whose date
// falls in the requested range, each one pointing back at the page and line
// that defines it. Nothing is stored here — the range is the only input and the
// fence in a page is the only output of an edit.
func (s *Server) handleAgenda(w http.ResponseWriter, r *http.Request) {
	from := strings.TrimSpace(r.URL.Query().Get("from"))
	to := strings.TrimSpace(r.URL.Query().Get("to"))
	now := time.Now()
	if from == "" {
		from = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.Local).Format("2006-01-02")
	}
	if to == "" {
		to = time.Date(now.Year(), now.Month()+2, 0, 0, 0, 0, 0, time.Local).Format("2006-01-02")
	}
	for _, d := range []string{from, to} {
		if _, err := time.Parse("2006-01-02", d); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "dates are YYYY-MM-DD", "code": "invalid"})
			return
		}
	}
	if to < from {
		from, to = to, from
	}

	s.mu.RLock()
	ix := s.idx
	s.mu.RUnlock()
	events := []index.Event{}
	if ix != nil {
		var err error
		events, err = ix.Events(from, to)
		if err != nil {
			writeErr(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events, "from": from, "to": to})
}

func (s *Server) handleGetDB(w http.ResponseWriter, r *http.Request) {
	rel := cleanRel(r.URL.Query().Get("path"))
	s.mu.RLock()
	v := s.v
	s.mu.RUnlock()
	if !workspaceMatches(w, r, v) {
		return
	}
	if v == nil {
		writeErr(w, vault.ErrNotFound)
		return
	}
	db, err := v.DatabaseOf(rel)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"database": db, "rows": db.Rows})
}

func (s *Server) handleSetView(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path           string            `json:"path"`
		View           *string           `json:"view"`
		GroupBy        *string           `json:"groupBy"`
		Sort           *string           `json:"sort"`
		SortDir        *string           `json:"sortDir"`
		Filter         *string           `json:"filter"`
		Source         *string           `json:"source"`
		Fields         *string           `json:"fields"`
		Options        map[string]string `json:"options"`
		ExpectRevision string            `json:"expectRevision,omitempty"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	rel := cleanRel(in.Path)
	s.mu.Lock()
	v, ix := s.v, s.idx
	s.mu.Unlock()
	if !workspaceMatches(w, r, v) {
		return
	}
	if v == nil {
		writeErr(w, vault.ErrNotFound)
		return
	}
	kv := map[string]string{}
	if in.View != nil {
		switch strings.ToLower(*in.View) {
		case "table", "board", "list":
			kv["view"] = strings.ToLower(*in.View)
		}
	}
	if in.GroupBy != nil {
		kv["group-by"] = strings.TrimSpace(*in.GroupBy)
	}
	if in.Sort != nil {
		kv["sort"] = strings.TrimSpace(*in.Sort)
	}
	if in.SortDir != nil {
		if strings.EqualFold(*in.SortDir, "desc") {
			kv["sort-dir"] = "desc"
		} else {
			kv["sort-dir"] = ""
		}
	}
	if in.Filter != nil {
		kv["filter"] = strings.TrimSpace(*in.Filter)
	}
	if in.Source != nil {
		kv["source"] = strings.TrimSpace(*in.Source)
	}
	if in.Fields != nil {
		kv["fields"] = strings.TrimSpace(*in.Fields)
	}
	for k, v := range in.Options {
		if k = strings.TrimSpace(k); k != "" {
			kv["options-"+k] = strings.TrimSpace(v)
		}
	}
	db, p, err := v.SetViewChecked(rel, kv, in.ExpectRevision)
	if err != nil {
		writeErr(w, err)
		return
	}
	if ix != nil {
		_ = ix.Upsert(p)
	}
	s.notifyFS(r, v, []string{rel}, nil)
	writeJSON(w, http.StatusOK, map[string]any{"database": db, "page": p})
}

func (s *Server) handleSetProp(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path  string `json:"path"`
		Key   string `json:"key"`
		Value string `json:"value"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	rel := cleanRel(in.Path)
	s.mu.Lock()
	v, ix := s.v, s.idx
	s.mu.Unlock()
	if !workspaceMatches(w, r, v) {
		return
	}
	if v == nil {
		writeErr(w, vault.ErrNotFound)
		return
	}
	p, err := v.SetProp(rel, in.Key, in.Value)
	if err != nil {
		writeErr(w, err)
		return
	}
	if ix != nil {
		_ = ix.Upsert(p)
	}
	s.notifyFS(r, v, []string{rel}, nil)
	writeJSON(w, http.StatusOK, map[string]any{"page": p})
}

func (s *Server) handleAddRow(w http.ResponseWriter, r *http.Request) {
	var in struct {
		DB    string            `json:"db"`
		Title string            `json:"title"`
		Props map[string]string `json:"props"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	dbRel := cleanRel(in.DB)
	s.mu.Lock()
	v, ix := s.v, s.idx
	s.mu.Unlock()
	if !workspaceMatches(w, r, v) {
		return
	}
	if v == nil {
		writeErr(w, vault.ErrNotFound)
		return
	}
	p, err := v.AddRow(dbRel, in.Title, in.Props)
	if err != nil {
		writeErr(w, err)
		return
	}
	if ix != nil {
		_ = ix.Upsert(p)
	}
	s.notifyFS(r, v, []string{p.Path}, nil)
	writeJSON(w, http.StatusOK, map[string]any{"page": p})
}
