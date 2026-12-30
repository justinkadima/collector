package vault

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	WikiReference = "wiki"
	PageReference = "markdown"
	FileReference = "attachment"
)

// Reference carries the original destination and its byte span in the body.
// Keeping the raw spelling makes a later previewed rewrite possible without
// rebuilding the rest of the Markdown. Lines are one-based.
type Reference struct {
	Kind   string `json:"kind"`
	Target string `json:"target"`
	Line   int    `json:"line"`
	Start  int    `json:"start"`
	End    int    `json:"end"`
}

var (
	fenceLinkRe = regexp.MustCompile("^\\s*(" + "`{3,}|~{3,}" + ")")
	schemeRe    = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)
)

func externalReference(raw string) bool {
	return schemeRe.MatchString(raw) || strings.HasPrefix(raw, "//") || strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "#")
}

func escapedEnd(s string, i int, end byte) int {
	for i < len(s) {
		if s[i] == '\\' && i+1 < len(s) {
			i += 2
			continue
		}
		if s[i] == end {
			return i
		}
		if s[i] == '[' && end == ']' {
			return -1
		}
		i++
	}
	return -1
}

func whitespace(c byte) bool { return c == ' ' || c == '\t' || c == '\r' }

// markdownDestination parses the supported inline Markdown link syntax,
// including angle brackets, escaped spaces/punctuation, balanced parentheses,
// and an optional quoted title. The span excludes angle brackets and title.
func markdownDestination(s string, open int) (start, end, after int, ok bool) {
	i := open + 1
	for i < len(s) && whitespace(s[i]) {
		i++
	}
	if i >= len(s) {
		return
	}
	if s[i] == '<' {
		start = i + 1
		end = escapedEnd(s, start, '>')
		if end < 0 {
			return 0, 0, 0, false
		}
		i = end + 1
	} else {
		start = i
		depth := 0
		for i < len(s) {
			c := s[i]
			if c == '\\' && i+1 < len(s) {
				i += 2
				continue
			}
			if c == '(' {
				depth++
			}
			if c == ')' {
				if depth == 0 {
					break
				}
				depth--
			}
			if whitespace(c) {
				break
			}
			i++
		}
		if depth != 0 {
			return 0, 0, 0, false
		}
		end = i
	}
	if start == end {
		return 0, 0, 0, false
	}
	for i < len(s) && whitespace(s[i]) {
		i++
	}
	if i < len(s) && (s[i] == '"' || s[i] == '\'') {
		quote := s[i]
		q := escapedEnd(s, i+1, quote)
		if q < 0 {
			return 0, 0, 0, false
		}
		i = q + 1
		for i < len(s) && whitespace(s[i]) {
			i++
		}
	}
	if i >= len(s) || s[i] != ')' {
		return 0, 0, 0, false
	}
	return start, end, i + 1, true
}

// References scans the supported inline syntax outside fenced and inline code.
// External URLs, absolute URLs/paths and same-page anchors are not local
// reference diagnostics. All occurrences are retained, not deduplicated.
func References(body string) []Reference {
	out := []Reference{}
	offset := 0
	var fence byte
	fenceLen := 0
	for n, line := range strings.Split(body, "\n") {
		if m := fenceLinkRe.FindStringSubmatch(line); m != nil {
			if fence == 0 {
				fence = m[1][0]
				fenceLen = len(m[1])
			} else if fence == m[1][0] && len(m[1]) >= fenceLen && strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), string(fence))) == "" {
				fence = 0
			}
			offset += len(line) + 1
			continue
		}
		if fence != 0 {
			offset += len(line) + 1
			continue
		}
		for i := 0; i < len(line); {
			if line[i] == '\\' && i+1 < len(line) {
				i += 2
				continue
			}
			if line[i] == '`' {
				j := i + 1
				for j < len(line) && line[j] == '`' {
					j++
				}
				run := line[i:j]
				for k := j; k < len(line); {
					if line[k] != '`' {
						k++
						continue
					}
					l := k + 1
					for l < len(line) && line[l] == '`' {
						l++
					}
					if line[k:l] == run {
						j = l
						break
					}
					k = l
				}
				i = j
				continue
			}
			if strings.HasPrefix(line[i:], "[[") {
				j := i + 2
				for j < len(line) && line[j] != '[' && line[j] != ']' {
					j++
				}
				if j+1 < len(line) && line[j:j+2] == "]]" {
					part := line[i+2 : j]
					if k := strings.IndexAny(part, "#|"); k >= 0 {
						part = part[:k]
					}
					target := strings.TrimSpace(part)
					if target != "" {
						start := i + 2 + strings.Index(part, target)
						out = append(out, Reference{WikiReference, target, n + 1, offset + start, offset + start + len(target)})
					}
					i = j + 2
					continue
				}
			}
			image := line[i] == '!' && i+1 < len(line) && line[i+1] == '['
			if line[i] == '[' || image {
				label := i
				if image {
					label++
				}
				close := escapedEnd(line, label+1, ']')
				if close >= 0 && close+1 < len(line) && line[close+1] == '(' {
					start, end, after, ok := markdownDestination(line, close+1)
					if ok {
						raw := line[start:end]
						decoded, err := decodeDestination(raw)
						if !externalReference(unescapeDestination(raw)) {
							kind := FileReference
							if !image && err == nil && strings.EqualFold(path.Ext(decoded), ".md") {
								kind = PageReference
							}
							out = append(out, Reference{kind, raw, n + 1, offset + start, offset + end})
						}
						i = after
						continue
					}
				}
			}
			i++
		}
		offset += len(line) + 1
	}
	return out
}

// SplitDestination separates query/fragment syntax while preserving the raw
// spelling. Escaped delimiters are literal filename characters.
func SplitDestination(raw string) (string, string) {
	for i := 0; i < len(raw); i++ {
		if raw[i] == '\\' && i+1 < len(raw) {
			i++
			continue
		}
		if raw[i] == '#' || raw[i] == '?' {
			return raw[:i], raw[i:]
		}
	}
	return raw, ""
}

func unescapeDestination(raw string) string {
	var out strings.Builder
	for i := 0; i < len(raw); i++ {
		if raw[i] == '\\' && i+1 < len(raw) {
			c := raw[i+1]
			if c == ' ' || c == '\t' || (c >= 33 && c <= 126 && !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9'))) {
				i++
			}
		}
		out.WriteByte(raw[i])
	}
	return out.String()
}

func hexDigit(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

func decodeDestination(raw string) (string, error) {
	raw, _ = SplitDestination(raw)
	raw = unescapeDestination(raw)
	// A literal percent in older Markdown is valid unless it begins a
	// complete escape. Decode exactly once, leaving %2520 as literal %20.
	var fixed strings.Builder
	for i := 0; i < len(raw); i++ {
		if raw[i] == '%' && (i+2 >= len(raw) || !hexDigit(raw[i+1]) || !hexDigit(raw[i+2])) {
			fixed.WriteString("%25")
		} else {
			fixed.WriteByte(raw[i])
		}
	}
	decoded, err := url.PathUnescape(fixed.String())
	if err != nil || !utf8.ValidString(decoded) || strings.ContainsAny(decoded, "\\\x00\r\n") {
		return "", ErrInvalid
	}
	return decoded, nil
}

func validLinkPath(rel string) bool {
	if rel == "" || strings.ContainsAny(rel, "\\\x00\r\n") || !filepath.IsLocal(filepath.FromSlash(rel)) {
		return false
	}
	for _, p := range strings.Split(rel, "/") {
		if p == "" || p == "." || p == ".." || strings.HasPrefix(p, ".") || ignoredDirs[p] {
			return false
		}
	}
	return true
}

// ResolveRelative resolves actual relative Markdown paths, not wiki titles.
// Encoded traversal is checked after decoding and cannot escape the vault.
func ResolveRelative(from, raw string) (string, error) {
	if externalReference(unescapeDestination(raw)) {
		return "", ErrInvalid
	}
	decoded, err := decodeDestination(raw)
	if err != nil || decoded == "" || strings.HasPrefix(decoded, "/") {
		return "", ErrInvalid
	}
	joined := path.Clean(path.Join(path.Dir(from), decoded))
	if !validLinkPath(joined) {
		return "", ErrInvalid
	}
	return joined, nil
}

type LinkPage struct {
	Path  string `json:"path"`
	Title string `json:"title"`
}

type LinkResolution struct {
	Status     string     `json:"status"`
	Path       string     `json:"path,omitempty"`
	Candidates []LinkPage `json:"candidates,omitempty"`
}

type LinkResolver struct {
	titles map[string][]LinkPage
	paths  map[string][]LinkPage
	stems  map[string][]LinkPage
	exact  map[string]LinkPage
}

func trimMDExt(s string) string {
	if strings.HasSuffix(strings.ToLower(s), ".md") {
		return s[:len(s)-3]
	}
	return s
}

func NewLinkResolver(pages []LinkPage) *LinkResolver {
	r := &LinkResolver{titles: map[string][]LinkPage{}, paths: map[string][]LinkPage{}, stems: map[string][]LinkPage{}, exact: map[string]LinkPage{}}
	for _, p := range pages {
		if p.Title == "" {
			p.Title = trimMDExt(path.Base(p.Path))
		}
		r.titles[strings.ToLower(p.Title)] = append(r.titles[strings.ToLower(p.Title)], p)
		r.paths[strings.ToLower(trimMDExt(p.Path))] = append(r.paths[strings.ToLower(trimMDExt(p.Path))], p)
		r.exact[p.Path] = p
		r.stems[trimMDExt(p.Path)] = append(r.stems[trimMDExt(p.Path)], p)
	}
	return r
}

func resolution(candidates []LinkPage) LinkResolution {
	if len(candidates) == 0 {
		return LinkResolution{Status: "missing"}
	}
	if len(candidates) == 1 {
		return LinkResolution{Status: "resolved", Path: candidates[0].Path}
	}
	out := append([]LinkPage(nil), candidates...)
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return LinkResolution{Status: "ambiguous", Candidates: out}
}

// Bare names have no preferred folder (even a root note may have duplicates).
// A slash-qualified path is exact-first with no basename fallback. "./" makes
// a root-level path explicit, e.g. [[./Note.md]].
func (r *LinkResolver) Wiki(target string) LinkResolution {
	t := strings.TrimSpace(target)
	if t == "" {
		return LinkResolution{Status: "missing"}
	}
	if strings.Contains(t, "/") {
		t = strings.TrimPrefix(t, "./")
		if !validLinkPath(t) {
			return LinkResolution{Status: "invalid"}
		}
		if p, ok := r.exact[t]; ok {
			return resolution([]LinkPage{p})
		}
		if list := r.stems[t]; len(list) > 0 {
			return resolution(list)
		}
		return resolution(r.paths[strings.ToLower(trimMDExt(t))])
	}
	return resolution(r.titles[strings.ToLower(trimMDExt(t))])
}

func (r *LinkResolver) Markdown(rel string) LinkResolution {
	if p, ok := r.exact[rel]; ok {
		return resolution([]LinkPage{p})
	}
	return LinkResolution{Status: "missing"}
}

type LinkDiagnostic struct {
	Source string `json:"source"`
	Reference
	LinkResolution
}

// LinkPages derives candidates from the current tree without reading note
// contents. Symlinks are excluded rather than resolving outside the vault.
func (v *Vault) LinkPages() ([]LinkPage, error) {
	tree, err := v.Tree()
	if err != nil {
		return nil, err
	}
	var refs []LinkPage
	var walk func(*Node)
	walk = func(n *Node) {
		for _, c := range n.Children {
			if c.Dir {
				walk(c)
				continue
			}
			_, st, err := checkedPath(v.root, c.Path, false)
			if err != nil || !st.Mode().IsRegular() {
				continue
			}
			refs = append(refs, LinkPage{c.Path, c.Name})
		}
	}
	walk(tree)
	return refs, nil
}

// LinkScan reads current on-disk Markdown (not the disposable index).
func (v *Vault) LinkScan() (*LinkResolver, []Page, error) {
	refs, err := v.LinkPages()
	if err != nil {
		return nil, nil, err
	}
	var pages []Page
	for _, ref := range refs {
		p, err := v.Read(ref.Path)
		if err != nil {
			return nil, nil, fmt.Errorf("scan %s: %w", ref.Path, err)
		}
		pages = append(pages, p)
	}
	return NewLinkResolver(refs), pages, nil
}

// Diagnostics only reports actionable unresolved/ambiguous/invalid local
// references. It does not rewrite pages or read attachment contents.
func (v *Vault) Diagnostics() ([]LinkDiagnostic, error) {
	r, pages, err := v.LinkScan()
	if err != nil {
		return nil, err
	}
	out := []LinkDiagnostic{}
	for _, p := range pages {
		for _, ref := range References(p.Body) {
			var res LinkResolution
			if ref.Kind == WikiReference {
				res = r.Wiki(ref.Target)
			} else {
				rel, err := ResolveRelative(p.Path, ref.Target)
				switch {
				case err != nil:
					res = LinkResolution{Status: "invalid"}
				case ref.Kind == PageReference:
					res = r.Markdown(rel)
				default:
					_, st, err := checkedPath(v.root, rel, false)
					if errors.Is(err, os.ErrNotExist) {
						res = LinkResolution{Status: "missing", Path: rel}
					} else if err != nil || !st.Mode().IsRegular() {
						res = LinkResolution{Status: "invalid", Path: rel}
					} else {
						res = LinkResolution{Status: "resolved", Path: rel}
					}
				}
			}
			if res.Status != "resolved" {
				out = append(out, LinkDiagnostic{p.Path, ref, res})
			}
		}
	}
	return out, nil
}

// ExtractLinks retains the legacy convenience API for page link targets.
func ExtractLinks(body, fromPath string) []string {
	seen := map[string]bool{}
	var out []string
	for _, ref := range References(body) {
		target := ref.Target
		if ref.Kind == FileReference {
			continue
		}
		if ref.Kind == PageReference {
			var err error
			target, err = ResolveRelative(fromPath, target)
			if err != nil {
				continue
			}
		}
		key := ref.Kind + ":" + target
		if !seen[key] {
			seen[key] = true
			out = append(out, target)
		}
	}
	return out
}
