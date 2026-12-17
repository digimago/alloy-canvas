package core

import (
	"bytes"
	"errors"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/digimago/alloy-canvas/catalog"
	"github.com/grafana/alloy/syntax/ast"
	"github.com/grafana/alloy/syntax/parser"
	"github.com/grafana/alloy/syntax/printer"
)

// Edits splice the original text and then re-format it with the Alloy printer
// (docs/spikes.md, S2): the AST is only used to find byte ranges, so comments
// and expressions the editor does not understand stay where they are.

// Op is one edit operation.
type Op struct {
	Op         string     `json:"op"`
	Node       string     `json:"node,omitempty"`      // target node ID
	File       string     `json:"file,omitempty"`      // addBlock at the top level of a file; updateStdlib in a whole file
	Scope      string     `json:"scope,omitempty"`     // addBlock: scope ID (file:... or declare:...)
	Component  string     `json:"component,omitempty"` // addBlock: block name
	Label      string     `json:"label,omitempty"`     // addBlock, renameBlock, addNestedBlock
	Path       []BlockRef `json:"path,omitempty"`      // nested block the op works in
	Name       string     `json:"name,omitempty"`      // attribute or nested block name
	Value      string     `json:"value,omitempty"`     // setAttr: Alloy expression
	Ref        string     `json:"ref,omitempty"`       // connect, replaceRef: reference, e.g. loki.write.default.receiver
	Index      int        `json:"index,omitempty"`     // disconnect, replaceRef: list index; addNestedBlock: position (-1 = end)
	To         int        `json:"to,omitempty"`        // moveNestedBlock: new position among nested blocks
	RemoveRefs bool       `json:"removeRefs,omitempty"`
}

// BlockRef points at a nested block: the n-th block with that name.
type BlockRef struct {
	Name  string `json:"name"`
	Index int    `json:"index"`
}

// EditError is an operation that cannot be applied as asked (bad input, not
// a bug); the API reports it as 400.
type EditError struct{ Msg string }

func (e *EditError) Error() string { return e.Msg }

func editErr(format string, a ...any) error { return &EditError{Msg: fmt.Sprintf(format, a...)} }

var identRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Apply runs ops in order on files (path -> text; the files of the affected
// module directories) and returns the texts of the files that changed,
// formatted. Nothing is returned if any op fails.
func Apply(files map[string][]byte, ops []Op) (map[string][]byte, error) {
	work := map[string][]byte{}
	for p, b := range files {
		work[p] = b
	}
	touched := map[string]bool{}
	for i, op := range ops {
		p, out, err := applyOne(work, op)
		if err != nil {
			return nil, fmt.Errorf("op %d (%s): %w", i+1, op.Op, err)
		}
		formatted, err := Format(p, out)
		if err != nil {
			return nil, fmt.Errorf("op %d (%s) produced invalid Alloy (this is a bug): %w", i+1, op.Op, err)
		}
		work[p] = formatted
		touched[p] = true
	}
	changed := map[string][]byte{}
	for p := range touched {
		if !bytes.Equal(work[p], files[p]) {
			changed[p] = work[p]
		}
	}
	return changed, nil
}

// Format parses and prints a file; the result equals `alloy fmt` (spike S1).
func Format(name string, src []byte) ([]byte, error) {
	f, err := parser.ParseFile(name, src)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	if err := printer.Fprint(&b, f); err != nil {
		return nil, err
	}
	out := bytes.TrimRight(b.Bytes(), "\n")
	return append(out, '\n'), nil
}

// ---------- locating things ----------

// target is a parsed file with the scope and block an op works on.
type target struct {
	path    string
	src     []byte
	file    *ast.File
	s       *source
	scope   ast.Body       // body of the scope (file top level or declare)
	closing int            // offset to insert new statements in the scope (before the declare's '}' or EOF)
	declare *ast.BlockStmt // nil at file top level
	block   *ast.BlockStmt // the node's block (nil for scope-only lookups)
}

func parse(files map[string][]byte, p string) (*target, error) {
	src, ok := files[p]
	if !ok {
		return nil, editErr("file %s is not loaded", p)
	}
	f, err := parser.ParseFile(p, src)
	if err != nil {
		return nil, editErr("%s does not parse; fix it in the code first: %v", p, err)
	}
	s := newSource(p, src)
	s.setComments(f.Comments)
	return &target{path: p, src: src, file: f, s: s}, nil
}

// splitNodeID splits "scope/name.label" into scope and local part.
func splitNodeID(id string) (scope, local string) {
	i := strings.LastIndex(id, "/")
	if i < 0 {
		return "", id
	}
	return id[:i], id[i+1:]
}

// locateScope finds the file and body of a scope ID.
func locateScope(files map[string][]byte, scope string) (*target, error) {
	switch {
	case strings.HasPrefix(scope, "file:"):
		t, err := parse(files, strings.TrimPrefix(scope, "file:"))
		if err != nil {
			return nil, err
		}
		t.scope, t.closing = t.file.Body, len(t.src)
		return t, nil
	case strings.HasPrefix(scope, "declare:"):
		rest := strings.TrimPrefix(scope, "declare:")
		ns, label := path.Dir(rest), path.Base(rest)
		for p := range files {
			if path.Dir(p) != ns {
				continue
			}
			t, err := parse(files, p)
			if err != nil {
				continue
			}
			for _, st := range t.file.Body {
				if b, ok := st.(*ast.BlockStmt); ok && b.GetBlockName() == "declare" && b.Label == label {
					t.declare, t.scope, t.closing = b, b.Body, b.RCurlyPos.Offset()
					return t, nil
				}
			}
		}
		return nil, editErr("declare %q not found", label)
	}
	return nil, editErr("unknown scope %q", scope)
}

func localName(b *ast.BlockStmt) string {
	if b.Label == "" {
		return b.GetBlockName()
	}
	return b.GetBlockName() + "." + b.Label
}

// locateNode finds a node's block.
func locateNode(files map[string][]byte, id string) (*target, error) {
	scope, local := splitNodeID(id)
	t, err := locateScope(files, scope)
	if err != nil {
		return nil, err
	}
	for _, st := range t.scope {
		if b, ok := st.(*ast.BlockStmt); ok && localName(b) == local {
			t.block = b
			return t, nil
		}
	}
	return nil, editErr("block %s not found (was the file changed?)", local)
}

// nested walks a block path from a block.
func nested(b *ast.BlockStmt, p []BlockRef) (*ast.BlockStmt, error) {
	cur := b
	for _, r := range p {
		n := -1
		var found *ast.BlockStmt
		for _, st := range cur.Body {
			if x, ok := st.(*ast.BlockStmt); ok && x.GetBlockName() == r.Name {
				n++
				if n == r.Index {
					found = x
					break
				}
			}
		}
		if found == nil {
			return nil, editErr("nested block %s[%d] not found", r.Name, r.Index)
		}
		cur = found
	}
	return cur, nil
}

func findAttr(body ast.Body, name string) *ast.AttributeStmt {
	for _, st := range body {
		if a, ok := st.(*ast.AttributeStmt); ok && a.Name.Name == name {
			return a
		}
	}
	return nil
}

// ---------- splicing helpers ----------

func replace(src []byte, from, to int, text string) []byte {
	out := make([]byte, 0, len(src)+len(text))
	out = append(out, src[:from]...)
	out = append(out, text...)
	return append(out, src[to:]...)
}

func (s *source) lineStartOf(off int) int { return s.lines[s.line(off)-1] }

func (s *source) lineEndOf(off int) int {
	i := bytes.IndexByte(s.src[off:], '\n')
	if i < 0 {
		return len(s.src)
	}
	return off + i + 1
}

// stmtSpan is the byte range of a statement with its own leading comment and
// trailing comment, as whole lines.
func (s *source) stmtSpan(st ast.Stmt) (int, int) {
	start := ast.StartPos(st).Offset()
	from := s.lineStartOf(start)
	if c := s.leadingComment(start); c != "" {
		for i := len(s.comments) - 1; i >= 0; i-- {
			if string(s.src[s.comments[i].from:s.comments[i].to]) == c && s.comments[i].to <= start {
				from = s.lineStartOf(s.comments[i].from)
				break
			}
		}
	}
	return from, s.lineEndOf(ast.EndPos(st).Offset())
}

// insertAfterLast is where a new statement goes in a block body: at the start
// of the line after the last statement of the wanted kind, or right after
// '{' (then lineStart is false and the text needs a leading newline).
func insertAfterLast(s *source, body ast.Body, lcurly int, want func(ast.Stmt) bool) (at int, lineStart bool) {
	at = -1
	for _, st := range body {
		if want(st) {
			at = s.lineEndOf(ast.EndPos(st).Offset())
		}
	}
	if at < 0 {
		return lcurly + 1, false
	}
	return at, true
}

// attrLine is the text to insert for a new attribute at an insert point.
func attrLine(name, value string, lineStart bool) string {
	if lineStart {
		return fmt.Sprintf("%s = %s\n", name, value)
	}
	return fmt.Sprintf("\n%s = %s\n", name, value)
}

func isAttr(st ast.Stmt) bool { _, ok := st.(*ast.AttributeStmt); return ok }

// ---------- operations ----------

func applyOne(files map[string][]byte, op Op) (string, []byte, error) {
	switch op.Op {
	case "addBlock":
		return opAddBlock(files, op)
	case "removeBlock":
		return opRemoveBlock(files, op)
	case "renameBlock":
		return opRenameBlock(files, op)
	case "setAttr":
		return opSetAttr(files, op)
	case "unsetAttr":
		return opUnsetAttr(files, op)
	case "connect":
		return opConnect(files, op)
	case "disconnect":
		return opDisconnect(files, op)
	case "replaceRef":
		return opReplaceRef(files, op)
	case "updateStdlib":
		return opUpdateStdlib(files, op)
	case "addNestedBlock":
		return opAddNested(files, op)
	case "removeNestedBlock":
		return opRemoveNested(files, op)
	case "moveNestedBlock":
		return opMoveNested(files, op)
	}
	return "", nil, editErr("unknown op %q", op.Op)
}

func scopeRefs(scope ast.Body) map[string]bool {
	out := map[string]bool{}
	for _, st := range scope {
		if b, ok := st.(*ast.BlockStmt); ok {
			out[localName(b)] = true
		}
	}
	return out
}

func opAddBlock(files map[string][]byte, op Op) (string, []byte, error) {
	scope := op.Scope
	if scope == "" && op.File != "" {
		scope = "file:" + op.File
	}
	t, err := locateScope(files, scope)
	if err != nil {
		return "", nil, err
	}
	name := op.Component
	if !regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*$`).MatchString(name) {
		return "", nil, editErr("invalid component name %q", name)
	}
	label := op.Label
	taken := scopeRefs(t.scope)
	if label == "" {
		label = "default"
		for i := 2; taken[name+"."+label]; i++ {
			label = fmt.Sprintf("default_%d", i)
		}
	} else if !identRe.MatchString(label) {
		return "", nil, editErr("invalid label %q: use letters, digits and _", label)
	} else if taken[name+"."+label] {
		return "", nil, editErr("%s %q already exists here", name, label)
	}
	// Required attributes have no valid placeholder value, and the problems
	// list points them out; except a list of receivers (forward_to), which
	// starts as [], valid until there is somewhere to send to.
	text := fmt.Sprintf("\n%s %q {}\n", name, label)
	if c := catalog.Get(name); c != nil {
		var lists []string
		for _, f := range c.Args {
			if f.Kind == "attr" && !f.Optional && strings.HasPrefix(f.Type, "[]") && catalog.IsReceiverType(f.Type) {
				lists = append(lists, "\t"+f.Name+" = []\n")
			}
		}
		if len(lists) > 0 {
			text = fmt.Sprintf("\n%s %q {\n%s}\n", name, label, strings.Join(lists, ""))
		}
	}
	at := t.closing
	if t.declare != nil {
		at = t.s.lineStartOf(t.closing) // before the line with the declare's '}'
	}
	return t.path, replace(t.src, at, at, text), nil
}

func opRemoveBlock(files map[string][]byte, op Op) (string, []byte, error) {
	t, err := locateNode(files, op.Node)
	if err != nil {
		return "", nil, err
	}
	ref := localName(t.block)
	src := t.src
	if op.RemoveRefs {
		// Remove references one at a time, re-parsing in between.
		for range 1000 {
			cur := map[string][]byte{t.path: src}
			for k, v := range files {
				if k != t.path {
					cur[k] = v
				}
			}
			tt, err := locateNode(cur, op.Node)
			if err != nil {
				return "", nil, err
			}
			next, ok := removeOneRef(tt, ref)
			if !ok {
				t = tt
				break
			}
			src = next
		}
	}
	from, to := t.s.stmtSpan(t.block)
	return t.path, replace(t.src, from, to, ""), nil
}

// refUse is a plain reference found in a scope.
type refUse struct {
	path       string
	from, to   int // byte range of the reference path
	attr       *ast.AttributeStmt
	arr        *ast.ArrayExpr // the list it is in, if any
	elem       int            // index in arr
	inExpr     bool           // part of a larger expression
	ownerBlock *ast.BlockStmt
}

// refUses lists every reference in a scope's blocks (nested blocks included).
func refUses(s *source, scope ast.Body) []refUse {
	var out []refUse
	var walkBody func(owner *ast.BlockStmt, body ast.Body)
	walkBody = func(owner *ast.BlockStmt, body ast.Body) {
		for _, st := range body {
			switch x := st.(type) {
			case *ast.AttributeStmt:
				collectRefs(s, x, owner, &out)
			case *ast.BlockStmt:
				walkBody(owner, x.Body)
			}
		}
	}
	for _, st := range scope {
		if b, ok := st.(*ast.BlockStmt); ok && b.GetBlockName() != "declare" {
			walkBody(b, b.Body)
		}
	}
	return out
}

func collectRefs(s *source, a *ast.AttributeStmt, owner *ast.BlockStmt, out *[]refUse) {
	add := func(e ast.Expr, arr *ast.ArrayExpr, idx int, inExpr bool) {
		p, _ := refPath(e)
		from := ast.StartPos(e).Offset()
		*out = append(*out, refUse{path: p, from: from, to: ast.EndPos(e).Offset() + 1, attr: a, arr: arr, elem: idx, inExpr: inExpr, ownerBlock: owner})
	}
	if _, ok := refPath(a.Value); ok {
		add(a.Value, nil, 0, false)
		return
	}
	if arr, ok := a.Value.(*ast.ArrayExpr); ok {
		plain := true
		for _, el := range arr.Elements {
			if _, ok := refPath(el); !ok {
				plain = false
			}
		}
		if plain {
			for i, el := range arr.Elements {
				add(el, arr, i, false)
			}
			return
		}
	}
	var walk func(e ast.Expr)
	walk = func(e ast.Expr) {
		switch x := e.(type) {
		case *ast.IdentifierExpr, *ast.AccessExpr:
			if _, ok := refPath(x); ok {
				add(x, nil, 0, true)
				return
			}
			if ae, ok := x.(*ast.AccessExpr); ok {
				walk(ae.Value)
			}
		case *ast.ArrayExpr:
			for _, el := range x.Elements {
				walk(el)
			}
		case *ast.ObjectExpr:
			for _, f := range x.Fields {
				walk(f.Value)
			}
		case *ast.IndexExpr:
			walk(x.Value)
			walk(x.Index)
		case *ast.CallExpr:
			for _, arg := range x.Args {
				walk(arg)
			}
		case *ast.UnaryExpr:
			walk(x.Value)
		case *ast.BinaryExpr:
			walk(x.Left)
			walk(x.Right)
		case *ast.ParenExpr:
			walk(x.Inner)
		}
	}
	walk(a.Value)
}

func refersTo(p, ref string) bool { return strings.HasPrefix(p, ref+".") }

// removeOneRef removes the first plain reference to ref in the scope: a list
// element, or the whole attribute for a single reference. References inside
// larger expressions are left alone.
func removeOneRef(t *target, ref string) ([]byte, bool) {
	for _, u := range refUses(t.s, t.scope) {
		if u.inExpr || !refersTo(u.path, ref) || u.ownerBlock == t.block {
			continue
		}
		if u.arr != nil {
			from, to := elemSpan(t.s, u.arr, u.elem)
			return replace(t.src, from, to, ""), true
		}
		from, to := t.s.stmtSpan(u.attr)
		return replace(t.src, from, to, ""), true
	}
	return nil, false
}

// elemSpan is the range to cut to remove element i of a list, with its comma.
func elemSpan(s *source, arr *ast.ArrayExpr, i int) (int, int) {
	els := arr.Elements
	// In a multi-line list an element on its own line goes with its line
	// (comma and trailing comment included).
	start, end := ast.StartPos(els[i]).Offset(), ast.EndPos(els[i]).Offset()+1
	if s.onlySpaceBefore(start) {
		lineEnd := s.lineEndOf(end)
		after := strings.TrimSpace(string(s.src[end:lineEnd]))
		after = strings.TrimSpace(strings.TrimPrefix(after, ","))
		if after == "" || strings.HasPrefix(after, "//") {
			return s.lineStartOf(start), lineEnd
		}
	}
	if i+1 < len(els) {
		return ast.StartPos(els[i]).Offset(), ast.StartPos(els[i+1]).Offset()
	}
	if i > 0 {
		return ast.EndPos(els[i-1]).Offset() + 1, ast.EndPos(els[i]).Offset() + 1 + trailingComma(s, ast.EndPos(els[i]).Offset()+1)
	}
	// Only element: leave an empty list.
	return arr.LBrackPos.Offset() + 1, arr.RBrackPos.Offset()
}

func trailingComma(s *source, off int) int {
	rest := s.src[off:]
	n := len(rest) - len(bytes.TrimLeft(rest, " \t"))
	if n < len(rest) && rest[n] == ',' {
		return n + 1
	}
	return 0
}

func opRenameBlock(files map[string][]byte, op Op) (string, []byte, error) {
	t, err := locateNode(files, op.Node)
	if err != nil {
		return "", nil, err
	}
	switch t.block.GetBlockName() {
	case "declare", "export":
		return "", nil, editErr("renaming a %s changes other files; do it in the code for now", t.block.GetBlockName())
	}
	if t.block.Label == "" {
		return "", nil, editErr("this block has no label")
	}
	if !identRe.MatchString(op.Label) {
		return "", nil, editErr("invalid label %q: use letters, digits and _", op.Label)
	}
	oldRef := localName(t.block)
	newRef := t.block.GetBlockName() + "." + op.Label
	if oldRef == newRef {
		return t.path, t.src, nil
	}
	if scopeRefs(t.scope)[newRef] {
		return "", nil, editErr("%s already exists here", newRef)
	}
	// Collect replacements, then apply from the back so offsets stay valid.
	type rep struct {
		from, to int
		text     string
	}
	reps := []rep{}
	lp := t.block.LabelPos.Offset()
	end := lp + 1 + bytes.IndexByte(t.src[lp+1:], '"') + 1
	reps = append(reps, rep{lp, end, fmt.Sprintf("%q", op.Label)})
	for _, u := range refUses(t.s, t.scope) {
		if refersTo(u.path, oldRef) && string(t.src[u.from:u.from+len(oldRef)]) == oldRef {
			reps = append(reps, rep{u.from, u.from + len(oldRef), newRef})
		}
	}
	src := t.src
	sort.Slice(reps, func(i, j int) bool { return reps[i].from < reps[j].from })
	for i := len(reps) - 1; i >= 0; i-- {
		src = replace(src, reps[i].from, reps[i].to, reps[i].text)
	}
	return t.path, src, nil
}

func validateExpr(value string) error {
	if strings.TrimSpace(value) == "" {
		return editErr("empty value")
	}
	if _, err := parser.ParseExpression(value); err != nil {
		return editErr("not a valid Alloy expression: %v", err)
	}
	return nil
}

func blockAt(files map[string][]byte, op Op) (*target, *ast.BlockStmt, error) {
	t, err := locateNode(files, op.Node)
	if err != nil {
		return nil, nil, err
	}
	b, err := nested(t.block, op.Path)
	if err != nil {
		return nil, nil, err
	}
	return t, b, nil
}

func opSetAttr(files map[string][]byte, op Op) (string, []byte, error) {
	if !identRe.MatchString(op.Name) {
		return "", nil, editErr("invalid attribute name %q", op.Name)
	}
	if err := validateExpr(op.Value); err != nil {
		return "", nil, err
	}
	t, b, err := blockAt(files, op)
	if err != nil {
		return "", nil, err
	}
	if a := findAttr(b.Body, op.Name); a != nil {
		return t.path, replace(t.src, ast.StartPos(a.Value).Offset(), ast.EndPos(a.Value).Offset()+1, op.Value), nil
	}
	at, ls := insertAfterLast(t.s, b.Body, b.LCurlyPos.Offset(), isAttr)
	return t.path, replace(t.src, at, at, attrLine(op.Name, op.Value, ls)), nil
}

func opUnsetAttr(files map[string][]byte, op Op) (string, []byte, error) {
	t, b, err := blockAt(files, op)
	if err != nil {
		return "", nil, err
	}
	a := findAttr(b.Body, op.Name)
	if a == nil {
		return t.path, t.src, nil
	}
	from, to := t.s.stmtSpan(a)
	return t.path, replace(t.src, from, to, ""), nil
}

// wantsList reports whether connecting ref to attr adds to a list (forward_to
// = [a, b]) or sets the value itself (targets = x.targets, already a list).
func wantsList(t *target, op Op, a *ast.AttributeStmt) bool {
	argType := ""
	if len(op.Path) == 0 {
		if c := catalog.Get(t.block.GetBlockName()); c != nil {
			if f := c.Arg(op.Name); f != nil {
				argType = f.Type
			}
		}
	}
	// An export that is itself a list of the argument's type is the value.
	if et := refExportType(op.Ref); et != "" && argType != "" {
		return strings.HasPrefix(argType, "[]") && !strings.HasPrefix(et, "[]")
	}
	if a != nil {
		if _, ok := a.Value.(*ast.ArrayExpr); ok {
			return true
		}
	}
	if argType != "" {
		return strings.HasPrefix(argType, "[]") && isReceiverArg(argType)
	}
	return op.Name == "forward_to"
}

func isReceiverArg(t string) bool { return catalog.IsReceiverType(strings.TrimPrefix(t, "[]")) }

// refExportType is the catalog type of a reference to a builtin component's
// export, like loki.write.default.receiver; "" when it is not one.
func refExportType(ref string) string {
	parts := strings.Split(ref, ".")
	for i := len(parts) - 2; i >= 1; i-- {
		if c := catalog.Get(strings.Join(parts[:i], ".")); c != nil {
			if f := c.Export(parts[i+1]); f != nil {
				return f.Type
			}
			return ""
		}
	}
	return ""
}

func opConnect(files map[string][]byte, op Op) (string, []byte, error) {
	if _, err := parser.ParseExpression(op.Ref); err != nil || !regexp.MustCompile(`^[A-Za-z_][\w.]*$`).MatchString(op.Ref) {
		return "", nil, editErr("invalid reference %q", op.Ref)
	}
	t, b, err := blockAt(files, op)
	if err != nil {
		return "", nil, err
	}
	a := findAttr(b.Body, op.Name)
	list := wantsList(t, op, a)
	if a == nil {
		val := op.Ref
		if list {
			val = "[" + op.Ref + "]"
		}
		at, ls := insertAfterLast(t.s, b.Body, b.LCurlyPos.Offset(), isAttr)
		return t.path, replace(t.src, at, at, attrLine(op.Name, val, ls)), nil
	}
	if arr, ok := a.Value.(*ast.ArrayExpr); ok {
		for _, el := range arr.Elements {
			if p, ok := refPath(el); ok && p == op.Ref {
				return t.path, t.src, nil // already connected
			}
		}
		if len(arr.Elements) == 0 {
			at := arr.RBrackPos.Offset()
			return t.path, replace(t.src, at, at, op.Ref), nil
		}
		last := ast.EndPos(arr.Elements[len(arr.Elements)-1]).Offset() + 1
		if c := trailingComma(t.s, last); c > 0 {
			return t.path, replace(t.src, last+c, last+c, "\n"+op.Ref+","), nil
		}
		return t.path, replace(t.src, last, last, ", "+op.Ref), nil
	}
	if p, ok := refPath(a.Value); ok && p == op.Ref {
		return t.path, t.src, nil
	}
	from, to := ast.StartPos(a.Value).Offset(), ast.EndPos(a.Value).Offset()+1
	if list {
		if _, ok := refPath(a.Value); ok {
			return t.path, replace(t.src, from, to, "["+string(t.src[from:to])+", "+op.Ref+"]"), nil
		}
		return "", nil, editErr("%s is an expression; connect it in the code", op.Name)
	}
	return t.path, replace(t.src, from, to, op.Ref), nil
}

func opDisconnect(files map[string][]byte, op Op) (string, []byte, error) {
	t, b, err := blockAt(files, op)
	if err != nil {
		return "", nil, err
	}
	a := findAttr(b.Body, op.Name)
	if a == nil {
		return "", nil, editErr("%s is not set", op.Name)
	}
	if arr, ok := a.Value.(*ast.ArrayExpr); ok {
		if op.Index < 0 || op.Index >= len(arr.Elements) {
			return "", nil, editErr("%s has no element %d", op.Name, op.Index)
		}
		if _, ok := refPath(arr.Elements[op.Index]); !ok {
			return "", nil, editErr("element %d of %s is not a plain reference; edit it in the code", op.Index, op.Name)
		}
		from, to := elemSpan(t.s, arr, op.Index)
		return t.path, replace(t.src, from, to, ""), nil
	}
	if _, ok := refPath(a.Value); ok {
		from, to := t.s.stmtSpan(a)
		return t.path, replace(t.src, from, to, ""), nil
	}
	return "", nil, editErr("%s is an expression; edit it in the code", op.Name)
}

// opReplaceRef points one reference somewhere else, in place: element Index
// of a list, or the whole value. Used to put a component between two others.
func opReplaceRef(files map[string][]byte, op Op) (string, []byte, error) {
	if _, err := parser.ParseExpression(op.Ref); err != nil || !regexp.MustCompile(`^[A-Za-z_][\w.]*$`).MatchString(op.Ref) {
		return "", nil, editErr("invalid reference %q", op.Ref)
	}
	t, b, err := blockAt(files, op)
	if err != nil {
		return "", nil, err
	}
	a := findAttr(b.Body, op.Name)
	if a == nil {
		return "", nil, editErr("%s is not set", op.Name)
	}
	var el ast.Expr = a.Value
	if arr, ok := a.Value.(*ast.ArrayExpr); ok {
		if op.Index < 0 || op.Index >= len(arr.Elements) {
			return "", nil, editErr("%s has no element %d", op.Name, op.Index)
		}
		el = arr.Elements[op.Index]
	}
	if _, ok := refPath(el); !ok {
		return "", nil, editErr("%s is an expression; edit it in the code", op.Name)
	}
	return t.path, replace(t.src, ast.StartPos(el).Offset(), ast.EndPos(el).Offset()+1, op.Ref), nil
}

// opUpdateStdlib gives deprecated functions their new names: in one
// attribute (Node, Path, Name), one block with everything in it (Node), or a
// whole file (File). Each new name is the same function, so nothing changes
// in what the config does.
func opUpdateStdlib(files map[string][]byte, op Op) (string, []byte, error) {
	if op.Node == "" {
		src, ok := files[op.File]
		if !ok {
			return "", nil, editErr("file %s is not loaded", op.File)
		}
		f, err := parser.ParseFile(op.File, src)
		if err != nil {
			return "", nil, editErr("%s does not parse; fix that first", op.File)
		}
		out, n := renameCalls(src, deprecatedCalls(f), 0, len(src))
		if n == 0 {
			return "", nil, editErr("%s uses no deprecated functions", op.File)
		}
		return op.File, out, nil
	}
	t, b, err := blockAt(files, op)
	if err != nil {
		return "", nil, err
	}
	var scope ast.Node = b
	if op.Name != "" {
		a := findAttr(b.Body, op.Name)
		if a == nil {
			return "", nil, editErr("%s is not set", op.Name)
		}
		scope = a
	}
	from, to := ast.StartPos(scope).Offset(), ast.EndPos(scope).Offset()+1
	out, n := renameCalls(t.src, deprecatedCalls(scope), from, to)
	if n == 0 {
		return "", nil, editErr("no deprecated functions here")
	}
	return t.path, out, nil
}

func nestedBlocks(b *ast.BlockStmt) []*ast.BlockStmt {
	var out []*ast.BlockStmt
	for _, st := range b.Body {
		if x, ok := st.(*ast.BlockStmt); ok {
			out = append(out, x)
		}
	}
	return out
}

func opAddNested(files map[string][]byte, op Op) (string, []byte, error) {
	if !regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*$`).MatchString(op.Name) {
		return "", nil, editErr("invalid block name %q", op.Name)
	}
	if op.Label != "" && !identRe.MatchString(op.Label) {
		return "", nil, editErr("invalid label %q", op.Label)
	}
	t, b, err := blockAt(files, op)
	if err != nil {
		return "", nil, err
	}
	text := op.Name + " {}"
	if op.Label != "" {
		text = fmt.Sprintf("%s %q {}", op.Name, op.Label)
	}
	kids := nestedBlocks(b)
	var at int
	if op.Index >= 0 && op.Index < len(kids) {
		at, _ = t.s.stmtSpan(kids[op.Index])
	} else if len(kids) > 0 {
		at = t.s.lineEndOf(kids[len(kids)-1].RCurlyPos.Offset())
	} else {
		at, _ = insertAfterLast(t.s, b.Body, b.LCurlyPos.Offset(), isAttr)
	}
	return t.path, replace(t.src, at, at, "\n"+text+"\n"), nil
}

func opRemoveNested(files map[string][]byte, op Op) (string, []byte, error) {
	if len(op.Path) == 0 {
		return "", nil, editErr("no nested block given")
	}
	t, b, err := blockAt(files, op)
	if err != nil {
		return "", nil, err
	}
	from, to := t.s.stmtSpan(b)
	return t.path, replace(t.src, from, to, ""), nil
}

func opMoveNested(files map[string][]byte, op Op) (string, []byte, error) {
	if len(op.Path) == 0 {
		return "", nil, errors.New("no nested block given")
	}
	t, b, err := blockAt(files, op)
	if err != nil {
		return "", nil, err
	}
	parent, err := nested(t.block, op.Path[:len(op.Path)-1])
	if err != nil {
		return "", nil, err
	}
	kids := nestedBlocks(parent)
	from := -1
	for i, k := range kids {
		if k == b {
			from = i
		}
	}
	to := op.To
	if to < 0 || to >= len(kids) {
		return "", nil, editErr("position %d is out of range", to)
	}
	if to == from {
		return t.path, t.src, nil
	}
	cutFrom, cutTo := t.s.stmtSpan(b)
	moved := string(t.src[cutFrom:cutTo])
	// Insertion point in the original text: before kids[to] when moving up,
	// after kids[to] when moving down.
	var at int
	if to < from {
		at, _ = t.s.stmtSpan(kids[to])
	} else {
		_, at = t.s.stmtSpan(kids[to])
	}
	src := t.src
	if at > cutFrom {
		src = replace(src, at, at, "\n"+moved)
		src = replace(src, cutFrom, cutTo, "")
	} else {
		src = replace(src, cutFrom, cutTo, "")
		src = replace(src, at, at, moved+"\n")
	}
	return t.path, src, nil
}
