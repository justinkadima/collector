package vault

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReferencesKeepExactDestinationsAndSkipExamples(t *testing.T) {
	body := "[[Dup#Heading|shown]] and [[Folder/Note]]\n" +
		"[encoded](../Folder/Caf%C3%A9%20Notes.md#heading \"title\") [angle](<../Folder/Space Name.md>)\n" +
		"[escaped](../Folder/Space\\ Name.md) ![asset](../attachments/100%25.png) [literal](../attachments/a%2520b.pdf)\n" +
		"[paren](../attachments/file\\(x\\).pdf) [hash](../attachments/a%23b.pdf)\n" +
		"[https](https://example.com/a.md) [ftp](ftp://example.com/a.md) [remote](//example.com/a.md) [mail](mailto:x@y.com) [anchor](#here)\n" +
		"`[[code]] [example](none.md)` \\[[escaped]]\n```md\n[[fenced]] [test](none.md)\n```\n[[After]]\n"
	refs := References(body)
	want := []string{"Dup", "Folder/Note", "../Folder/Caf%C3%A9%20Notes.md#heading", "../Folder/Space Name.md", "../Folder/Space\\ Name.md", "../attachments/100%25.png", "../attachments/a%2520b.pdf", "../attachments/file\\(x\\).pdf", "../attachments/a%23b.pdf", "After"}
	if len(refs) != len(want) {
		t.Fatalf("references: %+v", refs)
	}
	for i, r := range refs {
		if r.Target != want[i] || body[r.Start:r.End] != r.Target || r.Line != strings.Count(body[:r.Start], "\n")+1 {
			t.Fatalf("reference %d %+v", i, r)
		}
	}
	if refs[0].Kind != WikiReference || refs[2].Kind != PageReference || refs[5].Kind != FileReference {
		t.Fatal(refs)
	}
}

func TestRelativeDestinations(t *testing.T) {
	for _, c := range []struct{ raw, want string }{
		{"../Folder/Caf%C3%A9%20Notes.md#heading", "Folder/Café Notes.md"},
		{"../Folder/Space\\ Name.md", "Folder/Space Name.md"},
		{"../Folder/Space Name.md", "Folder/Space Name.md"},
		{"../assets/a%2520b.pdf", "assets/a%20b.pdf"},
		{"../assets/a%20b.pdf", "assets/a b.pdf"},
		{"../assets/100%.pdf", "assets/100%.pdf"},
		{"../assets/a%23b.pdf", "assets/a#b.pdf"},
		{"../assets/a\\#b.pdf", "assets/a#b.pdf"},
		{"../assets/X%2FY.pdf", "assets/X/Y.pdf"},
		{"../assets/file\\(x\\).pdf", "assets/file(x).pdf"},
	} {
		got, err := ResolveRelative("Notes/Home.md", c.raw)
		if err != nil || got != c.want {
			t.Errorf("%q = %q, %v; want %q", c.raw, got, err, c.want)
		}
	}
	for _, raw := range []string{"../../outside.md", "%2e%2e/%2e%2e/outside.md", "../.collector/index.db", "%2Foutside.md", "../%ff", "../%00", "https://example.com/a.md", "../assets/%5Cescape"} {
		if _, err := ResolveRelative("Notes/Home.md", raw); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", raw, err)
		}
	}
}

func TestWikiResolverDoesNotPickDuplicateOrFallback(t *testing.T) {
	r := NewLinkResolver([]LinkPage{{"Dup.md", "Dup"}, {"A/Dup.md", "Dup"}, {"B/Café.md", "Café"}, {"A/Note.md", "Note"}, {"A/Note.md.md", "Note.md"}})
	for _, target := range []string{"Dup", "dup.md"} {
		res := r.Wiki(target)
		if res.Status != "ambiguous" || len(res.Candidates) != 2 || res.Candidates[0].Path != "A/Dup.md" || res.Candidates[1].Path != "Dup.md" {
			t.Fatalf("ambiguous %q: %+v", target, res)
		}
	}
	for target, want := range map[string]string{"./Dup.md": "Dup.md", "A/Dup": "A/Dup.md", "CAFÉ": "B/Café.md", "A/Note.md": "A/Note.md", "A/Note.md.md": "A/Note.md.md"} {
		if res := r.Wiki(target); res.Status != "resolved" || res.Path != want {
			t.Errorf("%s = %+v", target, res)
		}
	}
	if res := r.Wiki("Missing/Dup"); res.Status != "missing" {
		t.Fatal(res)
	}
	if res := r.Wiki("../Dup"); res.Status != "invalid" {
		t.Fatal(res)
	}
	if res := r.Markdown("Missing/Dup.md"); res.Status != "missing" {
		t.Fatal(res)
	}
	if res := r.Markdown("A/Dup.md"); res.Path != "A/Dup.md" {
		t.Fatal(res)
	}
}

func TestLinkDiagnosticsReadsActualPathsWithoutChangingFiles(t *testing.T) {
	root := t.TempDir()
	v, _ := New(root)
	trashWrite(t, root, "Dup.md", "root")
	trashWrite(t, root, "A/Dup.md", "nested")
	trashWrite(t, root, "A/Café Notes.md", "unicode")
	trashWrite(t, root, "assets/100%.pdf", "bytes")
	trashWrite(t, root, "assets/a%20b.pdf", "literal encoded-looking name")
	body := "[[Dup]] [[./Dup.md]] [[Absent/Dup]] [[Missing]]\n" +
		"[encoded](../A/Caf%C3%A9%20Notes.md#part) [escaped](../A/Café\\ Notes.md) [missing](../A/Absent.md)\n" +
		"![ok](../assets/100%25.pdf) [ok](../assets/a%2520b.pdf) ![missing](../assets/Absent.png)\n" +
		"[escape](../../outside.md) [remote](https://example.com/none.md) `[[example]]`\n"
	trashWrite(t, root, "Notes/Home.md", body)
	issues, err := v.Diagnostics()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"Dup": "ambiguous", "Absent/Dup": "missing", "Missing": "missing", "../A/Absent.md": "missing", "../assets/Absent.png": "missing", "../../outside.md": "invalid"}
	if len(issues) != len(want) {
		t.Fatalf("issues %+v", issues)
	}
	for _, issue := range issues {
		if issue.Source != "Notes/Home.md" || want[issue.Target] != issue.Status {
			t.Fatalf("unexpected %+v", issue)
		}
	}
	trashRead(t, root, "Notes/Home.md", body)
	trashRead(t, root, "assets/100%.pdf", "bytes")
	outside := t.TempDir()
	trashWrite(t, outside, "secret.pdf", "outside")
	if err := os.Symlink(outside, filepath.Join(root, "linked")); err == nil {
		trashWrite(t, root, "Unsafe.md", "[outside](linked/secret.pdf)\n")
		issues, err = v.Diagnostics()
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, i := range issues {
			if i.Source == "Unsafe.md" && i.Status == "invalid" {
				found = true
			}
		}
		if !found {
			t.Fatal(issues)
		}
		if _, err := v.FilePath("linked/secret.pdf"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("unsafe file path %v", err)
		}
	}
}
