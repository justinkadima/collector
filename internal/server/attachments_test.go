package server

import (
	"encoding/base64"
	"encoding/json"
	"html"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestAttachmentServingAndExport(t *testing.T) {
	s, v, _ := testServer(t)
	s.token = "test-token"
	h := s.routes()
	if err := os.MkdirAll(filepath.Join(v.Root(), "assets", "Deep"), 0755); err != nil {
		t.Fatal(err)
	}
	// Verify exact bytes and a stable MIME type for each recognized renderer
	// extension, independent of platform MIME registration.
	groups := map[string]string{
		".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp", ".bmp": "image/bmp", ".svg": "image/svg+xml", ".avif": "image/avif", ".heic": "image/heic", ".tiff": "image/tiff",
		".mp4": "video/mp4", ".webm": "video/webm", ".mov": "video/quicktime", ".m4v": "video/mp4", ".mkv": "video/x-matroska", ".ogv": "video/ogg",
		".mp3": "audio/mpeg", ".wav": "audio/wav", ".m4a": "audio/mp4", ".ogg": "audio/ogg", ".oga": "audio/ogg", ".flac": "audio/flac", ".aac": "audio/aac", ".opus": "audio/ogg", ".pdf": "application/pdf",
	}
	call := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("X-Collector-Token", s.token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for ext, mt := range groups {
		rel := "assets/Deep/Café a%20 &(x)#" + ext
		raw := "exact " + ext
		writeFile(t, v, rel, raw)
		w := call("GET", "/files?path="+url.QueryEscape(rel), "")
		if w.Code != 200 || w.Body.String() != raw || w.Header().Get("Content-Type") != mt {
			t.Fatalf("%s: %d %s %s", rel, w.Code, w.Header().Get("Content-Type"), w.Body.String())
		}
		encoded := strings.Join([]string{"assets", "Deep", url.PathEscape(filepath.Base(rel))}, "/")
		input := `<img src="collector-asset:` + html.EscapeString(encoded) + `"><a href="https://example.invalid/a%20b">remote</a>`
		out := inlineAssets(input, v)
		want := "data:" + mt + ";base64," + base64.StdEncoding.EncodeToString([]byte(raw))
		if !strings.Contains(out, want) || !strings.Contains(out, `href="https://example.invalid/a%20b"`) {
			t.Fatalf("%s: %s", rel, out)
		}
	}
	outside := t.TempDir()
	_ = os.WriteFile(filepath.Join(outside, "secret.png"), []byte("secret"), 0600)
	invalid := []string{"assets/missing.png", "../secret.png", "assets/../assets/Deep/Café a%20 &(x)#.png", ".collector/index.db"}
	if os.Symlink(outside, filepath.Join(v.Root(), "linked")) == nil {
		invalid = append(invalid, "linked/secret.png")
	}
	for _, rel := range invalid {
		if w := call("GET", "/files?path="+url.QueryEscape(rel), ""); w.Code != 404 {
			t.Fatalf("served %q: %d", rel, w.Code)
		}
		body, _ := json.Marshal(map[string]string{"path": rel})
		if w := call("POST", "/api/open-file", string(body)); w.Code < 400 {
			t.Fatalf("opened %q: %d", rel, w.Code)
		}
		out := inlineAssets(`<img src="collector-asset:`+html.EscapeString(rel)+`">`, v)
		if out != `<img src="">` {
			t.Fatalf("inlined %q: %s", rel, out)
		}
	}
	// Larger assets are linked by exact file URI, not copied into HTML.
	rel := "assets/Big %20 &.pdf"
	abs, _ := v.Abs(rel)
	f, err := os.Create(abs)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(maxInline + 1); err != nil {
		t.Fatal(err)
	}
	f.Close()
	out := inlineAssets(`<a href="collector-asset:assets/Big%20%2520%20%26.pdf">large</a>`, v)
	if !strings.Contains(out, `href="`+html.EscapeString(fileURL(abs))+`"`) || !strings.Contains(out, "%2520") {
		t.Fatal(out)
	}
}

func TestConcurrentUploadExactBytes(t *testing.T) {
	s, v, _ := testServer(t)
	s.token = "test-token"
	h := s.routes()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			raw := strings.Repeat("x", i+1)
			r := httptest.NewRequest("POST", "/api/upload?name=File.pdf&page=Notes%2FDeep%2FPage.md", strings.NewReader(raw))
			r.Header.Set("X-Collector-Token", s.token)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != 200 {
				t.Errorf("upload: %d %s", w.Code, w.Body.String())
				return
			}
			var response struct{ Attachment attachResp }
			if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
				t.Error(err)
				return
			}
			a := response.Attachment
			p, err := v.FilePath(a.Path)
			if err != nil {
				t.Error(err)
				return
			}
			b, err := os.ReadFile(p)
			if err != nil || string(b) != raw || a.Href != "../../"+a.Path || a.Size != int64(len(raw)) {
				t.Errorf("bad attachment: %+v %q %v", a, b, err)
			}
		}(i)
	}
	wg.Wait()
	entries, err := os.ReadDir(filepath.Join(v.Root(), "attachments"))
	if err != nil || len(entries) != 8 {
		t.Fatal(entries, err)
	}
}
