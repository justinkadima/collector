package index

import (
	"github.com/justinkadima/collector/internal/vault"
	"path/filepath"
	"testing"
)

func TestBacklinksResolveAfterBulkInsertAndDuplicateTopologyChanges(t *testing.T) {
	ix, err := Open(filepath.Join(t.TempDir(), "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer ix.Close()
	// Link source appears before either destination in the bulk rebuild.
	pages := []vault.Page{{Path: "Notes/Source.md", Title: "Source", Body: "[[Dup]] [[Missing/Dup]]"},
		{Path: "Notes/Explicit.md", Title: "Explicit", Body: "[real](../A/Dup.md#section) [[A/Dup]] [wrong](../Missing/Dup.md)"},
		{Path: "A/Dup.md", Title: "Dup"}}
	if err := ix.ReplaceAll(pages); err != nil {
		t.Fatal(err)
	}
	check := func(path string, n int) {
		t.Helper()
		refs, err := ix.Backlinks(path, "Dup")
		if err != nil || len(refs) != n {
			t.Fatalf("%s: %+v %v; want %d", path, refs, err, n)
		}
	}
	check("A/Dup.md", 2)
	if err := ix.Upsert(vault.Page{Path: "Dup.md", Title: "Dup"}); err != nil {
		t.Fatal(err)
	}
	check("A/Dup.md", 1)
	check("Dup.md", 0)
	if res, err := ix.ResolveDetailed("Dup"); err != nil || res.Status != "ambiguous" || len(res.Candidates) != 2 {
		t.Fatalf("%+v %v", res, err)
	}
	if _, ok := ix.Resolve("Missing/Dup"); ok {
		t.Fatal("incorrect basename fallback")
	}
	if err := ix.Remove("Dup.md"); err != nil {
		t.Fatal(err)
	}
	check("A/Dup.md", 2)
	if err := ix.Upsert(vault.Page{Path: "Notes/Source.md", Title: "Source", Body: "`[[Dup]]`"}); err != nil {
		t.Fatal(err)
	}
	check("A/Dup.md", 1)
}
