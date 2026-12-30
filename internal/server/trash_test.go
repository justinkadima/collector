package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/justinkadima/collector/internal/vault"
)

func TestTrashRoutes(t *testing.T) {
	s, v, _ := testServer(t)
	s.token = "test-token"
	writeFile(t, v, "Other.md", "[[Note]]")
	if err := os.Mkdir(filepath.Join(v.Root(), "Folder"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, v, "Folder/Note.md", "uniquequartz [[Other]]")
	s.reindexAll(v, s.idx)
	handler := s.routes()
	call := func(method, url string, body any, want int, auth bool) *httptest.ResponseRecorder {
		t.Helper()
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(method, url, strings.NewReader(string(raw)))
		if auth {
			req.Header.Set("X-Collector-Token", s.token)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s: got %d want %d: %s", method, url, rec.Code, want, rec.Body.String())
		}
		return rec
	}
	call(http.MethodGet, "/api/trash", nil, 401, false)
	call(http.MethodPost, "/api/trash/restore", map[string]string{}, 401, false)
	call(http.MethodPost, "/api/delete", map[string]string{"path": "../Other.md"}, 400, true)
	call(http.MethodPost, "/api/delete", map[string]string{"path": "Folder"}, 200, true)
	if hits, _ := s.idx.Search("uniquequartz", 10); len(hits) != 0 {
		t.Fatal(hits)
	}
	list := call(http.MethodGet, "/api/trash", nil, 200, true)
	var out struct {
		Workspace string             `json:"workspace"`
		Entries   []vault.TrashEntry `json:"entries"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &out); err != nil || len(out.Entries) != 1 || out.Workspace != v.Root() || out.Entries[0].Path != "Folder" {
		t.Fatalf("list %+v %v", out, err)
	}
	id := out.Entries[0].ID
	call(http.MethodPost, "/api/trash/restore", map[string]string{"id": id, "workspace": "different"}, 409, true)
	call(http.MethodPost, "/api/trash/restore", map[string]string{"id": "../Folder", "workspace": v.Root()}, 400, true)
	if err := os.Mkdir(filepath.Join(v.Root(), "Folder"), 0o755); err != nil {
		t.Fatal(err)
	}
	call(http.MethodPost, "/api/trash/restore", map[string]string{"id": id, "workspace": v.Root()}, 409, true)
	call(http.MethodPost, "/api/trash/restore", map[string]string{"id": id, "workspace": v.Root(), "target": "Recovery"}, 200, true)
	if hits, err := s.idx.Search("uniquequartz", 10); err != nil || len(hits) != 1 || hits[0].Path != "Recovery/Note.md" {
		t.Fatalf("search %+v %v", hits, err)
	}
	if p, ok := s.idx.Resolve("Note"); !ok || p != "Recovery/Note.md" {
		t.Fatalf("resolve %s %v", p, ok)
	}
	if refs, err := s.idx.Backlinks("Other.md", "Other"); err != nil || len(refs) != 1 || refs[0].Path != "Recovery/Note.md" {
		t.Fatalf("backlinks %+v %v", refs, err)
	}
	call(http.MethodGet, "/api/page?path=Recovery%2FNote.md", nil, 200, true)
	call(http.MethodPost, "/api/trash/restore", map[string]string{"id": id, "workspace": v.Root()}, 404, true)
}
