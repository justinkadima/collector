package vault

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// Relocation describes a path change which actually succeeded on disk.
type Relocation struct {
	From      string `json:"from"`
	To        string `json:"to"`
	Directory bool   `json:"directory"`
}

func RelocatedPath(rel string, moves []Relocation) string {
	for _, m := range moves {
		if rel == m.From {
			rel = m.To
		} else if m.Directory && strings.HasPrefix(rel, m.From+"/") {
			rel = m.To + strings.TrimPrefix(rel, m.From)
		}
	}
	return rel
}

type LinkChange struct {
	Line        int    `json:"line"`
	Kind        string `json:"kind"`
	Before      string `json:"before"`
	After       string `json:"after"`
	Destination string `json:"destination"`
	start, end  int
}

type LinkFilePlan struct {
	Path     string       `json:"path"`
	Changes  []LinkChange `json:"changes"`
	revision string
}

type LinkSkip struct {
	Path   string `json:"path"`
	Line   int    `json:"line"`
	Target string `json:"target"`
	Reason string `json:"reason"`
}

type LinkPlan struct {
	Moves   []Relocation   `json:"moves"`
	Files   []LinkFilePlan `json:"files"`
	Skipped []LinkSkip     `json:"skipped"`
	// Only in memory: original topology plus paths of moved objects/targets
	// and their on-disk identities. No second copy of any note is retained.
	Before       []LinkPage `json:"-"`
	destinations map[string]fs.FileInfo
}

func relativeSpelling(source, target string) (string, error) {
	rel, err := filepath.Rel(filepath.FromSlash(path.Dir(source)), filepath.FromSlash(target))
	if err != nil {
		return "", err
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	for i, p := range parts {
		if p != ".." && p != "." {
			parts[i] = url.PathEscape(p)
		}
	}
	spelling := strings.Join(parts, "/")
	if externalReference(spelling) {
		spelling = "./" + spelling
	}
	// Verify the generated spelling resolves exactly, including literal %,
	// escaped spaces, parentheses, ampersands and Unicode.
	got, err := ResolveRelative(source, spelling)
	if err != nil || got != target {
		return "", ErrInvalid
	}
	return spelling, nil
}

func qualifiedWiki(rel string) (string, error) {
	// A wiki target cannot contain these delimiters without changing its
	// grammar. Do not guess or corrupt an alias or heading fragment.
	if strings.ContainsAny(rel, "[]#|\r\n") {
		return "", ErrInvalid
	}
	if !strings.Contains(rel, "/") {
		return "./" + rel, nil
	}
	return rel, nil
}

// PlanRelocations uses the pre-move topology and current saved bytes, not the
// possibly stale search index. It is read-only. The actual destination(s) are
// the paths chosen by the successful move, even when a collision added a suffix.
func (v *Vault) PlanRelocations(before []LinkPage, moves []Relocation) (*LinkPlan, error) {
	return v.PlanRelocationsWithRecent(before, moves, nil, nil)
}

// The immediate pre-move topology also resolves links written during an
// unreviewed rename chain. If competing histories imply different targets,
// leave the reference for manual review instead of guessing.
func (v *Vault) PlanRelocationsWithRecent(before []LinkPage, moves []Relocation, recent []LinkPage, recentMoves []Relocation) (*LinkPlan, error) {
	plan := &LinkPlan{Moves: append([]Relocation(nil), moves...), Before: append([]LinkPage(nil), before...), Files: []LinkFilePlan{}, Skipped: []LinkSkip{}, destinations: map[string]fs.FileInfo{}}
	if len(moves) == 0 {
		return plan, nil
	}
	after, pages, err := v.LinkScan()
	if err != nil {
		return nil, err
	}
	oldResolver := NewLinkResolver(before)
	oldByNew := map[string]string{}
	for _, p := range before {
		oldByNew[RelocatedPath(p.Path, moves)] = p.Path
	}
	recentByNew := map[string]string{}
	for _, p := range recent {
		recentByNew[RelocatedPath(p.Path, recentMoves)] = p.Path
	}
	recentResolver := NewLinkResolver(recent)
	// Every move destination must still exist. For a rename chain, check its
	// final destination rather than the now-absent intermediate name.
	for i, m := range moves {
		dest := RelocatedPath(m.To, moves[i+1:])
		_, info, err := checkedPath(v.root, dest, false)
		if err != nil || info.IsDir() != m.Directory {
			return nil, fmt.Errorf("relocation destination %s changed", dest)
		}
		plan.destinations[dest] = info
	}
	addDestination := func(rel string) {
		if _, ok := plan.destinations[rel]; ok {
			return
		}
		// Missing targets are deliberately rebased to the same intended path,
		// but no link is claimed to be resolved if its file is absent.
		_, info, err := checkedPath(v.root, rel, false)
		if err == nil && (info.IsDir() || info.Mode().IsRegular()) {
			plan.destinations[rel] = info
		}
	}
	skip := func(p Page, ref Reference, reason string) {
		plan.Skipped = append(plan.Skipped, LinkSkip{p.Path, ref.Line, ref.Target, reason})
	}
	for _, p := range pages {
		oldSource := oldByNew[p.Path]
		sourceMoves := moves
		recentSource := recentByNew[p.Path]
		if oldSource == "" && recentSource != "" {
			oldSource = recentSource
			sourceMoves = recentMoves
		}
		if oldSource == "" {
			oldSource = p.Path
		}
		file := LinkFilePlan{Path: p.Path, revision: p.Hash}
		for _, ref := range References(p.Body) {
			var destination, replacement string
			if ref.Kind == WikiReference {
				original := oldResolver.Wiki(ref.Target)
				wikiMoves := moves
				if len(recent) > 0 {
					latest := recentResolver.Wiki(ref.Target)
					if original.Status == "missing" && latest.Status == "resolved" {
						original = latest
						wikiMoves = recentMoves
					} else if original.Status == "resolved" && latest.Status == "resolved" &&
						RelocatedPath(original.Path, moves) != RelocatedPath(latest.Path, recentMoves) {
						if RelocatedPath(original.Path, moves) != original.Path || RelocatedPath(latest.Path, recentMoves) != latest.Path {
							skip(p, ref, "different targets before consecutive renames; choose manually")
						}
						continue
					}
				}
				if original.Status == "ambiguous" {
					for _, candidate := range original.Candidates {
						if RelocatedPath(candidate.Path, wikiMoves) != candidate.Path {
							skip(p, ref, "original wiki title was ambiguous; choose a target manually")
							break
						}
					}
					continue
				}
				if original.Status != "resolved" {
					continue
				}
				destination = RelocatedPath(original.Path, wikiMoves)
				current := after.Wiki(ref.Target)
				if current.Status == "resolved" && current.Path == destination {
					continue
				}
				affected := destination != original.Path
				// A rename can also make an unrelated old unique title ambiguous.
				if !affected && current.Status == "ambiguous" {
					for _, candidate := range current.Candidates {
						if old := oldByNew[candidate.Path]; old != "" && old != candidate.Path {
							affected = true
							break
						}
					}
				}
				if !affected {
					continue
				}
				if after.Markdown(destination).Status != "resolved" {
					skip(p, ref, "destination is no longer a visible page")
					continue
				}
				replacement, err = qualifiedWiki(destination)
				if err != nil || after.Wiki(replacement).Path != destination {
					skip(p, ref, "destination cannot be represented as an exact wiki path")
					continue
				}
			} else {
				oldTarget, err := ResolveRelative(oldSource, ref.Target)
				if err != nil {
					continue
				}
				destination = RelocatedPath(oldTarget, sourceMoves)
				if recentSource != "" && path.Dir(recentSource) != path.Dir(oldSource) {
					if latest, err := ResolveRelative(recentSource, ref.Target); err == nil && RelocatedPath(latest, recentMoves) != destination {
						skip(p, ref, "relative target differs across unreviewed folder moves; choose manually")
						continue
					}
				}
				if oldSource == p.Path && destination == oldTarget {
					continue
				}
				current, err := ResolveRelative(p.Path, ref.Target)
				if err == nil && current == destination {
					continue
				}
				spelling, err := relativeSpelling(p.Path, destination)
				if err != nil {
					skip(p, ref, "cannot represent destination as a safe relative path")
					continue
				}
				_, suffix := SplitDestination(ref.Target)
				replacement = spelling + suffix
			}
			if replacement == ref.Target || replacement == "" {
				continue
			}
			if _, _, err := checkedPath(v.root, destination, false); err != nil && !os.IsNotExist(err) {
				skip(p, ref, "destination is unsafe or unavailable")
				continue
			}
			// References are in source order; the actual write verifies each
			// byte span again against the full-file SHA-256 revision.
			file.Changes = append(file.Changes, LinkChange{Line: ref.Line, Kind: ref.Kind, Before: ref.Target, After: replacement, Destination: destination, start: ref.Start, end: ref.End})
			addDestination(destination)
		}
		if len(file.Changes) > 0 {
			plan.Files = append(plan.Files, file)
		}
	}
	sort.Slice(plan.Files, func(i, j int) bool { return plan.Files[i].Path < plan.Files[j].Path })
	return plan, nil
}

type LinkApplyResult struct {
	Path   string `json:"path"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

type preparedRewrite struct {
	path, abs, revision, content string
	mode                         fs.FileMode
}

// prepareLinkRewrite preserves every byte outside the reviewed destination
// spans, including unknown frontmatter, CRLF, trailing whitespace and aliases.
func (v *Vault) prepareLinkRewrite(file LinkFilePlan) (preparedRewrite, error) {
	abs, _, err := checkedPath(v.root, file.Path, false)
	if err != nil {
		return preparedRewrite{}, ErrConflict
	}
	raw, info, err := readForWrite(abs)
	if err != nil || info == nil || HashBytes(raw) != file.revision {
		return preparedRewrite{}, ErrConflict
	}
	_, body := splitFrontmatter(string(raw))
	offset := len(raw) - len(body)
	if offset < 0 || !strings.HasSuffix(string(raw), body) {
		return preparedRewrite{}, ErrInvalid
	}
	var out strings.Builder
	out.Write(raw[:offset])
	last := 0
	for _, change := range file.Changes {
		if change.start < last || change.end < change.start || change.end > len(body) || body[change.start:change.end] != change.Before {
			return preparedRewrite{}, ErrConflict
		}
		out.WriteString(body[last:change.start])
		out.WriteString(change.After)
		last = change.end
	}
	out.WriteString(body[last:])
	return preparedRewrite{file.Path, abs, file.revision, out.String(), info.Mode().Perm()}, nil
}

// ApplyLinkPlan first preflights every reviewed source revision and every
// observed destination identity. If preflight finds a conflict, no files are
// changed. Independent external writers can still race the final filesystem
// operation; each individual replacement rechecks the full-file revision.
func (v *Vault) ApplyLinkPlan(plan *LinkPlan) ([]LinkApplyResult, error) {
	unlock, err := v.lockWrite()
	if err != nil {
		return nil, err
	}
	defer unlock()
	for rel, previous := range plan.destinations {
		_, now, err := checkedPath(v.root, rel, false)
		if err != nil || !os.SameFile(previous, now) {
			return nil, fmt.Errorf("%w: destination %s changed since preview", ErrConflict, rel)
		}
	}
	results := make([]LinkApplyResult, len(plan.Files))
	prepared := make([]preparedRewrite, len(plan.Files))
	conflict := false
	for i, file := range plan.Files {
		results[i] = LinkApplyResult{Path: file.Path, Status: "skipped"}
		p, err := v.prepareLinkRewrite(file)
		if err != nil {
			conflict = true
			results[i].Status = "conflict"
			results[i].Error = err.Error()
		} else {
			prepared[i] = p
		}
	}
	if conflict {
		return results, nil
	}
	for i, p := range prepared {
		err := v.writeAtomicCheckedMode(p.abs, p.content, p.mode, func() error {
			if _, _, err := checkedPath(v.root, p.path, false); err != nil {
				return ErrConflict
			}
			return checkWriteRevision(p.abs, p.revision)
		})
		if err != nil {
			results[i].Status = "error"
			if errors.Is(err, ErrConflict) {
				results[i].Status = "conflict"
			}
			results[i].Error = err.Error()
		} else {
			results[i].Status = "updated"
		}
	}
	return results, nil
}
