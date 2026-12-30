package server

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRelocationPreviewApplyAndReplay(t *testing.T) {
	s, v, _ := testServer(t)
	s.token = "secret"
	writeFile(t, v, "Old.md", "original")
	writeFile(t, v, "Source.md", "[[Old#part|alias]] [file](Old.md)")
	s.reindexAll(v, s.idx)
	h := s.routes()
	call := func(method, path string, input any, auth bool, want int) map[string]any {
		t.Helper()
		raw, _ := json.Marshal(input)
		r := httptest.NewRequest(method, path, strings.NewReader(string(raw)))
		if auth {
			r.Header.Set("X-Collector-Token", s.token)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Code != want {
			t.Fatalf("%s %s: %d want %d: %s", method, path, rec.Code, want, rec.Body.String())
		}
		var obj map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &obj); err != nil {
			t.Fatal(err)
		}
		return obj
	}
	res := call("POST", "/api/rename", map[string]any{"path": "Old.md", "name": "New", "previewLinks": true}, true, 200)
	plan, ok := res["linkPlan"].(map[string]any)
	if !ok || len(plan["files"].([]any)) != 1 {
		t.Fatal(res)
	}
	id := plan["id"].(string)
	raw, _ := os.ReadFile(filepath.Join(v.Root(), "Source.md"))
	if string(raw) != "[[Old#part|alias]] [file](Old.md)" {
		t.Fatal("preview modified source")
	}
	call("POST", "/api/link-updates/apply", map[string]string{"id": id, "workspace": v.Root()}, false, 401)
	call("POST", "/api/link-updates/apply", map[string]string{"id": id, "workspace": "wrong"}, true, 409)
	res = call("POST", "/api/link-updates/apply", map[string]string{"id": id, "workspace": v.Root()}, true, 200)
	if res["updated"] != float64(1) {
		t.Fatal(res)
	}
	raw, _ = os.ReadFile(filepath.Join(v.Root(), "Source.md"))
	if string(raw) != "[[./New.md#part|alias]] [file](New.md)" {
		t.Fatalf("%q", raw)
	}
	if refs, err := s.idx.Backlinks("New.md", "New"); err != nil || len(refs) != 1 || refs[0].Path != "Source.md" {
		t.Fatalf("%+v %v", refs, err)
	}
	call("POST", "/api/link-updates/apply", map[string]string{"id": id, "workspace": v.Root()}, true, 409)

	// A later preview cannot overwrite a different edit, even at the same mtime.
	res = call("POST", "/api/rename", map[string]any{"path": "New.md", "name": "Again", "previewLinks": true}, true, 200)
	plan = res["linkPlan"].(map[string]any)
	id = plan["id"].(string)
	f := filepath.Join(v.Root(), "Source.md")
	st, _ := os.Stat(f)
	if err := os.WriteFile(f, append(raw, []byte(" outside")...), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(f, st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
	res = call("POST", "/api/link-updates/apply", map[string]string{"id": id, "workspace": v.Root()}, true, 200)
	if res["updated"] != float64(0) || res["results"].([]any)[0].(map[string]any)["status"] != "conflict" {
		t.Fatal(res)
	}
	got, _ := os.ReadFile(f)
	if string(got) != string(raw)+" outside" {
		t.Fatalf("external edit lost: %q", got)
	}
}

func TestTitleRenameChainSupersedesPreviews(t *testing.T) {
	s, v, _ := testServer(t)
	s.token = "secret"
	writeFile(t, v, "First.md", "body")
	writeFile(t, v, "Home.md", "[[First|alias]]")
	s.reindexAll(v, s.idx)
	h := s.routes()
	call := func(method, path string, input any, want int) map[string]any {
		t.Helper()
		raw, _ := json.Marshal(input)
		r := httptest.NewRequest(method, path, strings.NewReader(string(raw)))
		r.Header.Set("X-Collector-Token", s.token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Code != want {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body.String())
		}
		var res map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		return res
	}
	p, _ := v.Read("First.md")
	save := func(old, title, revision string) map[string]any {
		return call("PUT", "/api/page", map[string]any{"path": old, "title": title, "body": "body", "expectRevision": revision, "requireExisting": true, "previewLinks": true}, 200)
	}
	res := save("First.md", "Second", p.Hash)
	firstID := res["linkPlan"].(map[string]any)["id"].(string)
	writeFile(t, v, "Interim.md", "[[Second]]")
	nextRevision := res["page"].(map[string]any)["revision"].(string)
	res = save("Second.md", "Third", nextRevision)
	if res["supersededLinkPlan"] != firstID {
		t.Fatal(res)
	}
	id := res["linkPlan"].(map[string]any)["id"].(string)
	call("POST", "/api/link-updates/apply", map[string]string{"id": firstID, "workspace": v.Root()}, 409)
	res = call("POST", "/api/link-updates/apply", map[string]string{"id": id, "workspace": v.Root()}, 200)
	if res["updated"] != float64(2) {
		t.Fatal(res)
	}
	interim, _ := os.ReadFile(filepath.Join(v.Root(), "Interim.md"))
	if string(interim) != "[[./Third.md]]" {
		t.Fatalf("%q", interim)
	}
	raw, _ := os.ReadFile(filepath.Join(v.Root(), "Home.md"))
	if string(raw) != "[[./Third.md|alias]]" {
		t.Fatalf("%q", raw)
	}
	// An ordinary rename remains backward-compatible; no plan ever rewrites
	// links by itself and a caller that doesn't opt in receives none.
	res = call("POST", "/api/rename", map[string]string{"path": "Third.md", "name": "Fourth"}, 200)
	if _, ok := res["linkPlan"]; ok {
		t.Fatal(res)
	}
	raw, _ = os.ReadFile(filepath.Join(v.Root(), "Home.md"))
	if string(raw) != "[[./Third.md|alias]]" {
		t.Fatalf("%q", raw)
	}
}
