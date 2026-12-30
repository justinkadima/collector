package vault

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRelocationPreviewPreservesBytesAndRelativeTargets(t *testing.T) {
	root := t.TempDir()
	v, _ := New(root)
	text := "---\r\n# Preserve this comment and unknown YAML\r\ncustom: [one, two]\r\n---\r\n\r\n[[Note#part|alias]]\r\n[other](../Other.md#heading \"keep title\")\r\n![picture](../assets/Caf%C3%A9%20photo%2520.png)\r\n`[[Note]]`\r\n\r\n"
	trashWrite(t, root, "A/Note.md", text)
	trashWrite(t, root, "Other.md", "other")
	trashWrite(t, root, "assets/Café photo%20.png", "attachment bytes")
	trashWrite(t, root, "B/Source.md", "[[Note|given]] [local](../A/Note.md#x)\n\n```md\n[[Note]]\n```\n")
	trashWrite(t, root, "Deep/Folder/Existing.md", "destination")
	before, err := v.LinkPages()
	if err != nil {
		t.Fatal(err)
	}
	p, err := v.Move("A/Note.md", "Deep/Folder")
	if err != nil || p.Path != "Deep/Folder/Note.md" {
		t.Fatalf("%+v %v", p, err)
	}
	plan, err := v.PlanRelocations(before, []Relocation{{"A/Note.md", p.Path, false}})
	if err != nil || len(plan.Files) != 2 {
		t.Fatalf("plan %+v %v", plan, err)
	}
	trashRead(t, root, p.Path, text)
	trashRead(t, root, "B/Source.md", "[[Note|given]] [local](../A/Note.md#x)\n\n```md\n[[Note]]\n```\n")
	results, err := v.ApplyLinkPlan(plan)
	if err != nil || len(results) != 2 || results[0].Status != "updated" || results[1].Status != "updated" {
		t.Fatalf("%+v %v", results, err)
	}
	expected := strings.ReplaceAll(text, "../Other.md", "../../Other.md")
	expected = strings.ReplaceAll(expected, "../assets/", "../../assets/")
	// Bare wiki title remains unique and does not need rewriting on a move.
	trashRead(t, root, p.Path, expected)
	trashRead(t, root, "B/Source.md", "[[Note|given]] [local](../Deep/Folder/Note.md#x)\n\n```md\n[[Note]]\n```\n")
	trashRead(t, root, "assets/Café photo%20.png", "attachment bytes")
	if again, err := v.ApplyLinkPlan(plan); err == nil {
		for _, r := range again {
			if r.Status == "updated" {
				t.Fatal("stale preview replayed")
			}
		}
	}
}

func TestFolderRelocationRewritesOnlyBoundaryAndAffectedLinks(t *testing.T) {
	root := t.TempDir()
	v, _ := New(root)
	trashWrite(t, root, "Work/Note.md", "[inside](./Child.md) ![asset](./photo.png) [outside](../Other.md)")
	trashWrite(t, root, "Work/Child.md", "child")
	trashWrite(t, root, "Work/photo.png", "asset")
	trashWrite(t, root, "Workshop/Note.md", "untouched")
	trashWrite(t, root, "Other.md", "[[Work/Note#part|label]] [[Note]] ![image](Work/photo.png) [neighbor](Workshop/Note.md)")
	trashWrite(t, root, "Destination/Readme.md", "dest")
	before, _ := v.LinkPages()
	renamed, err := v.Move("Work", "Destination")
	if err != nil || renamed.Path != "Destination/Work" {
		t.Fatalf("%+v %v", renamed, err)
	}
	plan, err := v.PlanRelocations(before, []Relocation{{"Work", renamed.Path, true}})
	if err != nil || len(plan.Files) != 2 || len(plan.Skipped) != 1 {
		t.Fatalf("plan %+v %v", plan, err)
	}
	results, err := v.ApplyLinkPlan(plan)
	if err != nil || len(results) != 2 || results[0].Status != "updated" || results[1].Status != "updated" {
		t.Fatalf("%+v %v", results, err)
	}
	trashRead(t, root, "Destination/Work/Note.md", "[inside](./Child.md) ![asset](./photo.png) [outside](../../Other.md)")
	trashRead(t, root, "Other.md", "[[Destination/Work/Note.md#part|label]] [[Note]] ![image](Destination/Work/photo.png) [neighbor](Workshop/Note.md)")
	trashRead(t, root, "Destination/Work/photo.png", "asset")
	trashRead(t, root, "Workshop/Note.md", "untouched")
	if _, err := v.Move("Destination", "Destination/Work"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("self move: %v", err)
	}
}

func TestRelocationConflictDoesNotOverwriteAnySource(t *testing.T) {
	root := t.TempDir()
	v, _ := New(root)
	trashWrite(t, root, "Old.md", "old")
	trashWrite(t, root, "A.md", "[[Old]]")
	trashWrite(t, root, "B.md", "[reference](Old.md)")
	before, _ := v.LinkPages()
	p, err := v.Rename("Old.md", "New")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := v.PlanRelocations(before, []Relocation{{"Old.md", p.Path, false}})
	if err != nil || len(plan.Files) != 2 {
		t.Fatalf("%+v %v", plan, err)
	}
	st, err := os.Stat(filepath.Join(root, "B.md"))
	if err != nil {
		t.Fatal(err)
	}
	trashWrite(t, root, "B.md", "[reference](Old.md) external edit")
	if err := os.Chtimes(filepath.Join(root, "B.md"), st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
	results, err := v.ApplyLinkPlan(plan)
	if err != nil || len(results) != 2 || results[0].Status != "skipped" || results[1].Status != "conflict" {
		t.Fatalf("%+v %v", results, err)
	}
	trashRead(t, root, "A.md", "[[Old]]")
	trashRead(t, root, "B.md", "[reference](Old.md) external edit")
	// The destination is removed/reused before a newly prepared plan is applied.
	fresh, err := v.PlanRelocations(before, []Relocation{{"Old.md", p.Path, false}})
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Delete("New.md"); err != nil {
		t.Fatal(err)
	}
	trashWrite(t, root, "New.md", "replacement")
	if _, err := v.ApplyLinkPlan(fresh); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale destination %v", err)
	}
	trashRead(t, root, "A.md", "[[Old]]")
	trashRead(t, root, "New.md", "replacement")
}

func TestRenameAndMoveDoNotClobberCollisions(t *testing.T) {
	root := t.TempDir()
	v, _ := New(root)
	trashWrite(t, root, "Note.md", "first")
	// On case-sensitive filesystems these are different pages; do not lose
	// the second when doing a case-only rename.
	_, err := os.Lstat(filepath.Join(root, "note.md"))
	if os.IsNotExist(err) {
		trashWrite(t, root, "note.md", "second")
		p, err := v.Rename("Note.md", "note")
		if err != nil || p.Path != "note 2.md" {
			t.Fatalf("case collision %+v %v", p, err)
		}
		trashRead(t, root, "note.md", "second")
		trashRead(t, root, "note 2.md", "first")
	} else {
		p, err := v.Rename("Note.md", "note")
		if err != nil || p.Path != "note.md" {
			t.Fatalf("case alias %+v %v", p, err)
		}
		trashRead(t, root, "note.md", "first")
	}
	trashWrite(t, root, "A/Move.md", "source")
	trashWrite(t, root, "B/Move.md", "existing")
	p, err := v.Move("A/Move.md", "B")
	if err != nil || p.Path != "B/Move 2.md" {
		t.Fatalf("%+v %v", p, err)
	}
	trashRead(t, root, "B/Move.md", "existing")
	trashRead(t, root, "B/Move 2.md", "source")
	trashWrite(t, root, "X/Folder/Real.md", "source folder")
	trashWrite(t, root, "Y/Folder/Live.md", "existing folder")
	p, err = v.Move("X/Folder", "Y")
	if err != nil || p.Path != "Y/Folder 2" {
		t.Fatalf("%+v %v", p, err)
	}
	trashRead(t, root, "Y/Folder/Live.md", "existing folder")
	trashRead(t, root, "Y/Folder 2/Real.md", "source folder")
}

func TestRelocationTitleChainKeepsOriginalAlias(t *testing.T) {
	root := t.TempDir()
	v, _ := New(root)
	trashWrite(t, root, "A.md", "old")
	trashWrite(t, root, "Home.md", "[[A#section|label]]")
	before, _ := v.LinkPages()
	if _, err := v.Rename("A.md", "B"); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Rename("B.md", "C"); err != nil {
		t.Fatal(err)
	}
	plan, err := v.PlanRelocations(before, []Relocation{{"A.md", "B.md", false}, {"B.md", "C.md", false}})
	if err != nil || len(plan.Files) != 1 {
		t.Fatalf("%+v %v", plan, err)
	}
	results, err := v.ApplyLinkPlan(plan)
	if err != nil || results[0].Status != "updated" {
		t.Fatalf("%+v %v", results, err)
	}
	trashRead(t, root, "Home.md", "[[./C.md#section|label]]")
}

func TestDatabaseCompanionRenameReportsActualFolderAndGuardedRevision(t *testing.T) {
	root := t.TempDir()
	v, _ := New(root)
	trashWrite(t, root, "Tasks.md", "---\ntype: database\nsource: Tasks\ncustom: [a, b]\n---\n\nDescription\n")
	trashWrite(t, root, "Tasks/Row.md", "row")
	trashWrite(t, root, "Projects/Existing.md", "existing")
	p, err := v.Rename("Tasks.md", "Projects")
	if err != nil {
		t.Fatal(err)
	}
	move, moved, updated, err := v.SyncDBSourceRelocation("Tasks.md", p.Path, p.Hash)
	if err != nil || !moved || move.From != "Tasks" || move.To != "Projects 2" || updated.Props["source"] != "Projects 2" || updated.Hash == p.Hash {
		t.Fatalf("%+v %v %+v %v", move, moved, updated, err)
	}
	trashRead(t, root, "Projects 2/Row.md", "row")
	trashRead(t, root, "Projects/Existing.md", "existing")
	raw, err := os.ReadFile(filepath.Join(root, "Projects.md"))
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, line := range strings.Split(string(raw), "\n") {
		if !strings.HasPrefix(line, "updated: ") {
			kept = append(kept, line)
		}
	}
	if strings.Join(kept, "\n") != "---\ntype: database\nsource: Projects 2\ncustom: [a, b]\n---\n\nDescription\n" {
		t.Fatalf("unrelated source bytes changed: %q", raw)
	}
}
