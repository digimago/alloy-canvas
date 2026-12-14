package core

import (
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/grafana/alloy/syntax/ast"
	"github.com/grafana/alloy/syntax/parser"
	"github.com/grafana/alloy/syntax/token"
)

// ImportFix is an import whose path a rename rewrote, or could not rewrite.
type ImportFix struct {
	File   string `json:"file"`             // the importing file, at its new path
	Label  string `json:"label"`            // import.<kind> "<label>"
	Target string `json:"target"`           // what it should load now
	From   string `json:"from,omitempty"`   // the old path text
	To     string `json:"to,omitempty"`     // the new path text
	Reason string `json:"reason,omitempty"` // why it was not rewritten
}

// movePath maps a project path through a rename of from to to.
func movePath(p, from, to string) string {
	if p == from {
		return to
	}
	if rest, ok := strings.CutPrefix(p, from+"/"); ok {
		return to + "/" + rest
	}
	return p
}

// fixImports works out the text changes that keep every import.file and
// import.git loading the same module after from is renamed to to. files are
// the project's .alloy files before the rename; the result is keyed by the
// new paths and holds only files that changed. Only string literals in the
// path expression are rewritten; an import whose path cannot be fixed that
// way is reported in missed.
func fixImports(files map[string][]byte, beforeOpts, afterOpts Options, from, to string) (changed map[string][]byte, fixed, missed []ImportFix) {
	before := &analyzer{opts: beforeOpts, sources: map[string]*source{}}
	after := &analyzer{opts: afterOpts, sources: map[string]*source{}}
	paths := make([]string, 0, len(files))
	for f, src := range files {
		paths = append(paths, f)
		before.sources[f] = newSource(f, src)
		nf := movePath(f, from, to)
		after.sources[nf] = newSource(nf, src)
	}
	sort.Strings(paths)
	changed = map[string][]byte{}

	for _, f := range paths {
		pf, err := parser.ParseFile(f, files[f])
		if err != nil {
			continue
		}
		nf := movePath(f, from, to)
		sOld, sNew := before.sources[f], after.sources[nf]
		type edit struct {
			from, to int
			text     string
		}
		var edits []edit
		for _, b := range importBlocks(pf.Body) {
			old := before.resolveImport(b, sOld)
			if old.target == "" {
				continue
			}
			want := movePath(old.target, from, to)
			if now := after.resolveImport(b, sNew); now.target == want {
				continue
			}
			fix := ImportFix{File: nf, Label: b.GetBlockName() + ` "` + b.Label + `"`, Target: want}
			lit, text := rewriteImportPath(after, b, sNew, old.target, want)
			if lit == nil {
				fix.Reason = "its path is not a plain string that can be changed here"
				if usesEnv(b) {
					fix.Reason = "its path comes from sys.env, which is set where Alloy runs"
				}
				missed = append(missed, fix)
				continue
			}
			fix.From, fix.To = lit.Value, text
			fixed = append(fixed, fix)
			edits = append(edits, edit{ast.StartPos(lit).Offset(), ast.EndPos(lit).Offset() + 1, text})
		}
		if len(edits) == 0 {
			continue
		}
		sort.Slice(edits, func(i, j int) bool { return edits[i].from > edits[j].from })
		src := files[f]
		for _, e := range edits {
			src = replace(src, e.from, e.to, e.text)
		}
		changed[nf] = src
	}
	return changed, fixed, missed
}

// importBlocks finds import.file and import.git blocks, also inside declares.
func importBlocks(body ast.Body) []*ast.BlockStmt {
	var out []*ast.BlockStmt
	for _, st := range body {
		b, ok := st.(*ast.BlockStmt)
		if !ok {
			continue
		}
		switch b.GetBlockName() {
		case "import.file", "import.git":
			out = append(out, b)
		case "declare":
			out = append(out, importBlocks(b.Body)...)
		}
	}
	return out
}

// rewriteImportPath finds one string literal in the import's path expression
// that, changed, makes the import load want (as seen by a, the project after
// the rename). It returns the literal and its new text, or nil.
func rewriteImportPath(a *analyzer, b *ast.BlockStmt, s *source, oldTarget, want string) (*ast.LiteralExpr, string) {
	attr := "filename"
	if b.GetBlockName() == "import.git" {
		attr = "path"
	}
	var expr ast.Expr
	for _, st := range b.Body {
		if at, ok := st.(*ast.AttributeStmt); ok && at.Name.Name == attr {
			expr = at.Value
		}
	}
	var lits []*ast.LiteralExpr
	collectStrings(expr, &lits)
	pairs := renamePairs(oldTarget, want)
	if l, ok := expr.(*ast.LiteralExpr); ok && l.Kind == token.STRING {
		// A whole relative path: the importing file may have moved as well.
		if v, err := strconv.Unquote(l.Value); err == nil && !strings.HasPrefix(v, "/") {
			pairs = append(pairs, [2]string{v, relPath(path.Dir(s.path), want)}, [2]string{v, want})
		}
	}
	for _, pr := range pairs {
		for i := len(lits) - 1; i >= 0; i-- {
			lit := lits[i]
			v, err := strconv.Unquote(lit.Value)
			if err != nil {
				continue
			}
			nv, ok := replaceSegment(v, pr[0], pr[1])
			if !ok || nv == v {
				continue
			}
			text := strconv.Quote(nv)
			orig := lit.Value
			lit.Value = text
			got := a.resolveImport(b, s)
			lit.Value = orig
			if got.target == want {
				return lit, text
			}
		}
	}
	return nil, ""
}

// usesEnv reports whether an import's attributes call sys.env.
func usesEnv(b *ast.BlockStmt) bool {
	var calls func(e ast.Expr) bool
	calls = func(e ast.Expr) bool {
		switch x := e.(type) {
		case *ast.ParenExpr:
			return calls(x.Inner)
		case *ast.BinaryExpr:
			return calls(x.Left) || calls(x.Right)
		case *ast.CallExpr:
			if fn, _ := refPath(x.Value); fn == "sys.env" {
				return true
			}
			for _, arg := range x.Args {
				if calls(arg) {
					return true
				}
			}
		}
		return false
	}
	for _, st := range b.Body {
		if at, ok := st.(*ast.AttributeStmt); ok && calls(at.Value) {
			return true
		}
	}
	return false
}

func collectStrings(e ast.Expr, out *[]*ast.LiteralExpr) {
	switch x := e.(type) {
	case *ast.LiteralExpr:
		if x.Kind == token.STRING {
			*out = append(*out, x)
		}
	case *ast.ParenExpr:
		collectStrings(x.Inner, out)
	case *ast.BinaryExpr:
		collectStrings(x.Left, out)
		collectStrings(x.Right, out)
	case *ast.CallExpr:
		for _, arg := range x.Args {
			collectStrings(arg, out)
		}
	}
}

// renamePairs gives the path pieces to swap, smallest first: for
// modules/x.alloy -> lib/x.alloy that is modules -> lib, then the full paths.
func renamePairs(oldP, newP string) [][2]string {
	o, n := strings.Split(oldP, "/"), strings.Split(newP, "/")
	i := 0
	for i < len(o) && i < len(n) && o[i] == n[i] {
		i++
	}
	o, n = o[i:], n[i:]
	j := 0
	for j < len(o)-1 && j < len(n)-1 && o[len(o)-1-j] == n[len(n)-1-j] {
		j++
	}
	var out [][2]string
	add := func(a, b []string) {
		p := [2]string{strings.Join(a, "/"), strings.Join(b, "/")}
		if p[0] == "" {
			return
		}
		for _, q := range out {
			if q == p {
				return
			}
		}
		out = append(out, p)
	}
	add(o[:len(o)-j], n[:len(n)-j])
	add(o, n)
	add(strings.Split(oldP, "/"), strings.Split(newP, "/"))
	return out
}

// replaceSegment replaces the last occurrence of old in v that is made of
// whole path segments. An empty replacement drops the segments and a slash.
func replaceSegment(v, old, repl string) (string, bool) {
	for at := strings.LastIndex(v, old); at >= 0; at = strings.LastIndex(v[:at], old) {
		end := at + len(old)
		if (at > 0 && v[at-1] != '/') || (end < len(v) && v[end] != '/') {
			continue
		}
		if repl == "" {
			switch {
			case end < len(v):
				end++
			case at > 0:
				at--
			}
		}
		return v[:at] + repl + v[end:], true
	}
	return v, false
}

// relPath is the slash path from dir to target, both project paths.
func relPath(dir, target string) string {
	if dir == "." {
		return target
	}
	d, t := strings.Split(dir, "/"), strings.Split(target, "/")
	i := 0
	for i < len(d) && i < len(t) && d[i] == t[i] {
		i++
	}
	parts := make([]string, 0, len(d)-i+len(t)-i)
	for range d[i:] {
		parts = append(parts, "..")
	}
	parts = append(parts, t[i:]...)
	if len(parts) == 0 {
		return "."
	}
	return strings.Join(parts, "/")
}
