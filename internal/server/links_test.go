package server

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLinkDiagnosticsAndLiveResolveRoutes(t *testing.T) {
	s, v, _ := testServer(t)
	s.token = "test-token"
	if err := os.Mkdir(filepath.Join(v.Root(), "Folder"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, v, "Home.md", "[[Dup]] [missing](Missing.md) ![asset](absent.pdf)")
	writeFile(t, v, "Folder/Dup.md", "nested")
	s.reindexAll(v, s.idx)
	// External duplicate has not yet entered the disposable index.
	writeFile(t, v, "Dup.md", "root")
	h := s.routes()
	call := func(url string, auth bool, want int) map[string]any {
		t.Helper()
		req := httptest.NewRequest("GET", url, nil)
		if auth {
			req.Header.Set("X-Collector-Token", s.token)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s: %d %s", url, rec.Code, rec.Body.String())
		}
		var obj map[string]any
		if err := json.NewDecoder(strings.NewReader(rec.Body.String())).Decode(&obj); err != nil {
			t.Fatal(err)
		}
		return obj
	}
	call("/api/link-diagnostics", false, 401)
	res := call("/api/resolve?target=Dup", true, 200)
	if res["status"] != "ambiguous" || res["found"] != false || len(res["candidates"].([]any)) != 2 {
		t.Fatal(res)
	}
	res = call("/api/resolve?target=Folder%2FDup", true, 200)
	if res["path"] != "Folder/Dup.md" || res["found"] != true {
		t.Fatal(res)
	}
	res = call("/api/resolve?target=Missing%2FDup", true, 200)
	if res["status"] != "missing" || res["found"] != false {
		t.Fatal(res)
	}
	res = call("/api/link-diagnostics", true, 200)
	if res["workspace"] != v.Root() || len(res["diagnostics"].([]any)) != 3 {
		t.Fatal(res)
	}
}
