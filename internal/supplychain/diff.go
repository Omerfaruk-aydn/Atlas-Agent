package supplychain

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

// Change is one precise difference between a pinned item and what is
// loaded now.
type Change struct {
	// Field is the thing that changed, such as "description",
	// "input_schema.properties.path.type" or "scripts/setup.sh".
	Field string `json:"field"`
	// Op is "added", "removed" or "modified".
	Op     string `json:"op"`
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}

const (
	opAdded    = "added"
	opRemoved  = "removed"
	opModified = "modified"
)

// DiffTools lists the differences between two tool snapshots. Free text is
// compared as written; schema and annotations are compared leaf by leaf.
func DiffTools(old, cur ToolSnapshot) []Change {
	var out []Change
	text := func(field, a, b string) {
		switch {
		case a == b:
		case a == "":
			out = append(out, Change{Field: field, Op: opAdded, After: b})
		case b == "":
			out = append(out, Change{Field: field, Op: opRemoved, Before: a})
		default:
			out = append(out, Change{Field: field, Op: opModified, Before: a, After: b})
		}
	}
	text("name", old.Name, cur.Name)
	text("title", old.Title, cur.Title)
	text("description", old.Description, cur.Description)
	out = append(out, diffValues("input_schema", old.InputSchema, cur.InputSchema)...)
	out = append(out, diffValues("annotations", old.Annotations, cur.Annotations)...)
	return out
}

// diffValues compares two JSON values and reports every differing leaf.
func diffValues(root string, a, b any) []Change {
	fa, fb := map[string]string{}, map[string]string{}
	flatten(root, a, fa)
	flatten(root, b, fb)
	paths := make([]string, 0, len(fa)+len(fb))
	for p := range fa {
		paths = append(paths, p)
	}
	for p := range fb {
		if _, ok := fa[p]; !ok {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	var out []Change
	for _, p := range paths {
		av, aok := fa[p]
		bv, bok := fb[p]
		switch {
		case aok && bok && av != bv:
			out = append(out, Change{Field: p, Op: opModified, Before: av, After: bv})
		case aok && !bok:
			out = append(out, Change{Field: p, Op: opRemoved, Before: av})
		case !aok && bok:
			out = append(out, Change{Field: p, Op: opAdded, After: bv})
		}
	}
	return out
}

func flatten(path string, v any, out map[string]string) {
	switch t := v.(type) {
	case nil:
		if path != "" {
			return
		}
	case map[string]any:
		if len(t) == 0 {
			out[path] = "{}"
			return
		}
		for k, e := range t {
			flatten(path+"."+k, e, out)
		}
		return
	case []any:
		if len(t) == 0 {
			out[path] = "[]"
			return
		}
		for i, e := range t {
			flatten(fmt.Sprintf("%s[%d]", path, i), e, out)
		}
		return
	}
	data, err := CanonicalJSON(v)
	if err != nil {
		out[path] = fmt.Sprintf("<unencodable: %v>", err)
		return
	}
	out[path] = string(data)
}

// DiffIdentity compares a pinned (redacted) identity with the current one.
func DiffIdentity(old ServerIdentity, cur ServerIdentity) []Change {
	cur = cur.Redacted()
	var out []Change
	cmp := func(field, a, b string) {
		if a != b {
			op := opModified
			if a == "" {
				op = opAdded
			} else if b == "" {
				op = opRemoved
			}
			out = append(out, Change{Field: field, Op: op, Before: a, After: b})
		}
	}
	cmp("type", strings.ToLower(old.Type), strings.ToLower(cur.Type))
	cmp("command", old.Command, cur.Command)
	cmp("url", old.URL, cur.URL)
	oa, ca := strings.Join(old.Args, " "), strings.Join(cur.Args, " ")
	cmp("args", oa, ca)
	return out
}

// DiffTree compares a pinned skill or mode with its current files.
func DiffTree(old ItemPin, cur Tree) []Change {
	var out []Change
	seen := map[string]bool{}
	files := append([]TreeFile(nil), cur.Files...)
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	for _, f := range files {
		seen[f.Path] = true
		pin, ok := old.Files[f.Path]
		switch {
		case !ok:
			out = append(out, Change{Field: f.Path, Op: opAdded, After: fmt.Sprintf("%d bytes, %s", f.Size, shortHash(f.Hash))})
		case pin.Hash != f.Hash:
			out = append(out, Change{
				Field: f.Path, Op: opModified,
				Before: fmt.Sprintf("%d bytes, %s", pin.Size, shortHash(pin.Hash)),
				After:  fmt.Sprintf("%d bytes, %s", f.Size, shortHash(f.Hash)),
			})
		}
	}
	var gone []string
	for p := range old.Files {
		if !seen[p] {
			gone = append(gone, p)
		}
	}
	sort.Strings(gone)
	for _, p := range gone {
		pin := old.Files[p]
		out = append(out, Change{Field: p, Op: opRemoved, Before: fmt.Sprintf("%d bytes, %s", pin.Size, shortHash(pin.Hash))})
	}
	return out
}

func shortHash(h string) string {
	h = strings.TrimPrefix(h, HashPrefix)
	if len(h) > 12 {
		h = h[:12]
	}
	return h
}

// FormatChanges renders changes for a human. Texts are shown with invisible
// characters spelled out, and multi-line text as a line diff.
func FormatChanges(changes []Change) string {
	if len(changes) == 0 {
		return "No differences."
	}
	var b strings.Builder
	for _, c := range changes {
		switch c.Op {
		case opAdded:
			fmt.Fprintf(&b, "+ %s added: %s\n", c.Field, clip(RevealInvisible(c.After)))
		case opRemoved:
			fmt.Fprintf(&b, "- %s removed: %s\n", c.Field, clip(RevealInvisible(c.Before)))
		default:
			fmt.Fprintf(&b, "~ %s changed:\n%s\n", c.Field, indent(modifiedBody(c), "    "))
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func modifiedBody(c Change) string {
	before, after := RevealInvisible(c.Before), RevealInvisible(c.After)
	if !strings.Contains(before, "\n") && !strings.Contains(after, "\n") && utf8.RuneCountInString(before)+utf8.RuneCountInString(after) < 160 {
		return "- " + before + "\n+ " + after
	}
	return lineDiff(before, after) + "\n" + changedRegion(before, after)
}

// changedRegion names the smallest differing middle of two texts.
func changedRegion(a, b string) string {
	ra, rb := []rune(a), []rune(b)
	p := 0
	for p < len(ra) && p < len(rb) && ra[p] == rb[p] {
		p++
	}
	s := 0
	for s < len(ra)-p && s < len(rb)-p && ra[len(ra)-1-s] == rb[len(rb)-1-s] {
		s++
	}
	return fmt.Sprintf("changed region at character %d: %q -> %q", p+1, clipRunes(string(ra[p:len(ra)-s]), 200), clipRunes(string(rb[p:len(rb)-s]), 200))
}

func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}

func clip(s string) string {
	s = strings.ReplaceAll(s, "\n", `\n`)
	return clipRunes(s, 300)
}

func indent(s, prefix string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = prefix + l
	}
	return strings.Join(lines, "\n")
}

// maxDiffLines bounds the quadratic line diff.
const maxDiffLines = 1500

// lineDiff is a minimal line-based diff (longest common subsequence) with
// "- " and "+ " prefixes; unchanged lines are shown as context only next to
// a change.
func lineDiff(a, b string) string {
	la, lb := strings.Split(a, "\n"), strings.Split(b, "\n")
	if len(la) > maxDiffLines || len(lb) > maxDiffLines {
		return fmt.Sprintf("(text too long for a line diff: %d lines before, %d after)", len(la), len(lb))
	}
	dp := make([][]int, len(la)+1)
	for i := range dp {
		dp[i] = make([]int, len(lb)+1)
	}
	for i := len(la) - 1; i >= 0; i-- {
		for j := len(lb) - 1; j >= 0; j-- {
			if la[i] == lb[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else {
				dp[i][j] = max(dp[i+1][j], dp[i][j+1])
			}
		}
	}
	type op struct {
		tag  byte
		text string
	}
	var ops []op
	i, j := 0, 0
	for i < len(la) && j < len(lb) {
		switch {
		case la[i] == lb[j]:
			ops = append(ops, op{' ', la[i]})
			i++
			j++
		case dp[i+1][j] >= dp[i][j+1]:
			ops = append(ops, op{'-', la[i]})
			i++
		default:
			ops = append(ops, op{'+', lb[j]})
			j++
		}
	}
	for ; i < len(la); i++ {
		ops = append(ops, op{'-', la[i]})
	}
	for ; j < len(lb); j++ {
		ops = append(ops, op{'+', lb[j]})
	}
	var out []string
	for k, o := range ops {
		if o.tag != ' ' {
			out = append(out, string(o.tag)+" "+clipRunes(o.text, 400))
			continue
		}
		near := (k > 0 && ops[k-1].tag != ' ') || (k+1 < len(ops) && ops[k+1].tag != ' ')
		if near {
			out = append(out, "  "+clipRunes(o.text, 400))
		}
	}
	return strings.Join(out, "\n")
}
