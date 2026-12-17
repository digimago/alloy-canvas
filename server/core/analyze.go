package core

import (
	"fmt"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/digimago/alloy-canvas/catalog"
	"github.com/grafana/alloy/syntax/ast"
	"github.com/grafana/alloy/syntax/diag"
	"github.com/grafana/alloy/syntax/parser"
)

// Analyze builds the model for a set of files, keyed by slash-separated path.
// Files in the same directory form one module namespace: a declare in one of
// them can be used as a component in the others, as with import.file on a
// directory. Only files listed in show get nodes and edges in the result; the
// others are read for their declares.
func Analyze(files map[string][]byte, show []string, openedPath string) *Model {
	return AnalyzeWith(files, show, openedPath, Options{})
}

// AnalyzeWith is Analyze with options for resolving imports.
func AnalyzeWith(files map[string][]byte, show []string, openedPath string, opts Options) *Model {
	a := &analyzer{
		opts:         opts,
		model:        &Model{Path: openedPath, Alloy: catalog.AlloyVersion, Imports: []Import{}},
		sources:      map[string]*source{},
		asts:         map[string]*ast.File{},
		declares:     map[string]map[string]*declareInfo{},
		nodeDeclares: map[string]*declareInfo{},
	}
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	// Pass 1: parse, and collect declares per namespace.
	for _, p := range paths {
		s := newSource(p, files[p])
		a.sources[p] = s
		f, err := parser.ParseFile(p, files[p])
		if err != nil {
			a.parseProblems(s, err)
			continue
		}
		s.setComments(f.Comments)
		a.asts[p] = f
		a.collectDeclares(path.Dir(p), f.Body, s)
	}

	// Pass 2: nodes per scope, then edges.
	shown := map[string]bool{}
	for _, p := range show {
		shown[p] = true
	}
	for _, p := range paths {
		if !shown[p] {
			continue
		}
		s := a.sources[p]
		a.model.Files = append(a.model.Files, File{Path: p, Text: string(s.src), Hash: Hash(s.src), Broken: a.asts[p] == nil})
		if f := a.asts[p]; f != nil {
			sc := a.addScope(Scope{ID: "file:" + p, Kind: "file", Name: p, File: p})
			a.walkScope(sc, "", path.Dir(p), f.Body, s)
		}
	}
	for _, sc := range a.scopes {
		a.resolveScope(sc)
	}
	a.noOutputs()
	for _, p := range paths {
		if f := a.asts[p]; f != nil && shown[p] {
			a.deprecations(f, a.sources[p])
		}
	}
	a.model.Problems = append(a.model.Problems, a.problemsLater...)
	// Parse problems of files that are only read for their declares are not shown.
	a.model.Problems = slices.DeleteFunc(a.model.Problems, func(p Problem) bool { return !shown[p.File] })
	nsShown := map[string]bool{}
	for _, p := range show {
		nsShown[path.Dir(p)] = true
	}
	a.model.Declares = []Declare{}
	for ns, ds := range a.declares {
		if !nsShown[ns] {
			continue
		}
		for _, d := range ds {
			a.model.Declares = append(a.model.Declares, Declare{
				Name: d.name, Namespace: ns, File: d.file,
				Arguments: append([]string{}, d.arguments...), Exports: append([]string{}, d.exports...),
			})
		}
	}
	sort.Slice(a.model.Declares, func(i, j int) bool {
		return a.model.Declares[i].Namespace+"/"+a.model.Declares[i].Name < a.model.Declares[j].Namespace+"/"+a.model.Declares[j].Name
	})
	a.model.Layouts = map[string]Layout{}
	if a.model.Files == nil {
		a.model.Files = []File{}
	}
	if a.model.Problems == nil {
		a.model.Problems = []Problem{}
	}
	if a.model.Nodes == nil {
		a.model.Nodes = []Node{}
	}
	if a.model.Edges == nil {
		a.model.Edges = []Edge{}
	}
	if a.model.Scopes == nil {
		a.model.Scopes = []Scope{}
	}
	return a.model
}

type declareInfo struct {
	name      string
	file      string
	arguments []string
	exports   []string
	// exportRefs maps an export label to the reference its value holds, so the
	// type of a custom component's export can be traced to a builtin one.
	exportRefs map[string]string
}

type scopeState struct {
	Scope
	ns      string                 // module namespace (directory)
	refs    map[string]string      // ref -> node id
	imports map[string]*importInfo // import labels visible in this scope
	nodes   []int                  // indexes into model.Nodes
	src     *source
}

type analyzer struct {
	opts          Options
	model         *Model
	sources       map[string]*source
	asts          map[string]*ast.File
	declares      map[string]map[string]*declareInfo // namespace -> label -> info
	scopes        []*scopeState
	nodeDeclares  map[string]*declareInfo // imported component node -> its declare
	problemsLater []Problem
}

func (a *analyzer) parseProblems(s *source, err error) {
	a.model.Problems = append(a.model.Problems, diagProblems(s, err)...)
}

// diagProblems turns a parser error into problems with ranges.
func diagProblems(s *source, err error) []Problem {
	var ds diag.Diagnostics
	switch e := err.(type) {
	case diag.Diagnostics:
		ds = e
	case diag.Diagnostic:
		ds = diag.Diagnostics{e}
	default:
		return []Problem{{Severity: "error", Message: err.Error(), File: s.path}}
	}
	var out []Problem
	for _, d := range ds {
		end := d.EndPos.Offset
		if end <= d.StartPos.Offset {
			end = d.StartPos.Offset + 1
		}
		out = append(out, Problem{Severity: "error", Message: d.Message, File: s.path, Range: s.rng(d.StartPos.Offset, end)})
	}
	return out
}

func (a *analyzer) collectDeclares(ns string, body ast.Body, s *source) {
	for _, st := range body {
		b, ok := st.(*ast.BlockStmt)
		if !ok || b.GetBlockName() != "declare" {
			continue
		}
		d := &declareInfo{name: b.Label, file: s.path, exportRefs: map[string]string{}}
		for _, inner := range b.Body {
			ib, ok := inner.(*ast.BlockStmt)
			if !ok {
				continue
			}
			switch ib.GetBlockName() {
			case "argument":
				d.arguments = append(d.arguments, ib.Label)
			case "export":
				d.exports = append(d.exports, ib.Label)
				for _, ist := range ib.Body {
					if at, ok := ist.(*ast.AttributeStmt); ok && at.Name.Name == "value" {
						if p, ok := refPath(at.Value); ok {
							d.exportRefs[ib.Label] = p
						}
					}
				}
			}
		}
		if a.declares[ns] == nil {
			a.declares[ns] = map[string]*declareInfo{}
		}
		a.declares[ns][b.Label] = d
	}
}

func (a *analyzer) addScope(sc Scope) *scopeState {
	a.model.Scopes = append(a.model.Scopes, sc)
	st := &scopeState{Scope: sc, refs: map[string]string{}, imports: map[string]*importInfo{}}
	a.scopes = append(a.scopes, st)
	return st
}

// deprecations warns about deprecated function names in a file, on the
// innermost block that holds each.
func (a *analyzer) deprecations(f *ast.File, s *source) {
	for _, c := range deprecatedCalls(f) {
		r := s.rng(c.From, c.To)
		node := ""
		size := -1
		for _, n := range a.model.Nodes {
			if n.File == s.path && n.Range.From <= r.From && r.To <= n.Range.To && (size < 0 || n.Range.To-n.Range.From < size) {
				node, size = n.ID, n.Range.To-n.Range.From
			}
		}
		a.problemsLater = append(a.problemsLater, Problem{
			Severity: "warning", Message: deprecationMessage(c), File: s.path, Range: r, Node: node,
			Code: ProblemDeprecatedStdlib, Fix: &Fix{Old: c.Old, New: c.New, Edit: &TextEdit{From: r.From, To: r.To, Text: c.New}},
		})
	}
}

func (a *analyzer) problem(sev, msg string, s *source, r Range, node string) {
	a.problemsLater = append(a.problemsLater, Problem{Severity: sev, Message: msg, File: s.path, Range: r, Node: node})
}

// walkScope adds a node for every block in body.
func (a *analyzer) walkScope(sc *scopeState, parentNode, ns string, body ast.Body, s *source) {
	sc.ns, sc.src = ns, s
	// Import labels first: they decide which component names are "imported".
	for _, st := range body {
		if b, ok := st.(*ast.BlockStmt); ok && strings.HasPrefix(b.GetBlockName(), "import.") {
			info := a.resolveImport(b, s)
			sc.imports[b.Label] = info
			a.model.Imports = append(a.model.Imports, Import{
				Label: b.Label, Kind: info.kind, Scope: sc.ID, Node: sc.ID + "/" + b.GetBlockName() + "." + b.Label,
				Target: info.target, Note: info.note, Declares: a.importDeclares(info),
			})
		}
	}
	if parent := a.scopeByID(sc.Parent); parent != nil {
		for l, info := range parent.imports {
			if sc.imports[l] == nil {
				sc.imports[l] = info
			}
		}
	}

	for _, st := range body {
		b, ok := st.(*ast.BlockStmt)
		if !ok {
			// Top-level attributes are not valid Alloy config; Alloy reports them.
			continue
		}
		name := b.GetBlockName()
		start := b.NamePos.Offset()
		n := Node{
			ID:        sc.ID + "/" + name + "." + b.Label,
			Component: name,
			Label:     b.Label,
			Scope:     sc.ID,
			Parent:    parentNode,
			File:      s.path,
			Range:     s.rng(start, b.RCurlyPos.Offset()+1),
			Comment:   s.leadingComment(start),
			Exports:   []string{},
		}
		if b.Label == "" {
			n.ID = sc.ID + "/" + name
		}
		n.Attrs, n.Blocks = a.body(b.Body, s)
		a.hints(n.ID, nil, b.Body, s)

		switch {
		case name == "declare":
			// Its contents are child nodes in their own scope, not nested blocks.
			n.Kind, n.Attrs, n.Blocks = KindDeclare, []Attr{}, []Block{}
		case name == "argument":
			n.Kind, n.Ref, n.Exports = KindArgument, "argument."+b.Label, []string{"value"}
		case name == "export":
			n.Kind = KindExport
		case strings.HasPrefix(name, "import."):
			n.Kind = KindImport
			if info := sc.imports[b.Label]; info != nil {
				n.Target, n.Note = info.target, info.note
			}
		case configBlocks[name]:
			n.Kind = KindConfig
		default:
			n.Kind, n.Ref = KindComponent, name+"."+b.Label
			a.classify(sc, &n, b, s)
		}

		if n.Ref != "" {
			if _, dup := sc.refs[n.Ref]; dup {
				a.problem("error", fmt.Sprintf("%s %q is declared twice in this scope", name, b.Label), s, n.Range, n.ID)
				n.ID += fmt.Sprintf("#%d", n.Range.Line) // keep node IDs unique
			} else {
				sc.refs[n.Ref] = n.ID
			}
		}
		a.model.Nodes = append(a.model.Nodes, n)
		sc.nodes = append(sc.nodes, len(a.model.Nodes)-1)

		if n.Kind == KindDeclare {
			inner := a.addScope(Scope{
				ID: "declare:" + path.Join(ns, b.Label), Kind: "declare", Name: b.Label,
				File: s.path, Parent: sc.ID, Node: n.ID,
			})
			a.walkScope(inner, n.ID, ns, b.Body, s)
		}
	}
}

func (a *analyzer) scopeByID(id string) *scopeState {
	for _, sc := range a.scopes {
		if sc.ID == id {
			return sc
		}
	}
	return nil
}

// classify sets a component node's origin, exports and missing-argument
// problems.
func (a *analyzer) classify(sc *scopeState, n *Node, b *ast.BlockStmt, s *source) {
	name := n.Component
	if c := catalog.Get(name); c != nil {
		n.Origin = OriginBuiltin
		for _, e := range c.Exports {
			n.Exports = append(n.Exports, e.Name)
		}
		a.checkRequired(c.Args, b, n, s)
		a.relabelRules(c.Args, b.Body, n, s)
		return
	}
	if d := a.declares[sc.ns][name]; d != nil && !strings.Contains(name, ".") {
		n.Origin = OriginCustom
		n.Exports = append(n.Exports, d.exports...)
		n.Arguments = append([]string{}, d.arguments...)
		n.Defined = d.file
		return
	}
	if first, rest, ok := strings.Cut(name, "."); ok && sc.imports[first] != nil {
		n.Origin = OriginImported
		info := sc.imports[first]
		if d := a.importedDeclare(info, rest); d != nil {
			n.Exports = append(n.Exports, d.exports...)
			n.Arguments = append([]string{}, d.arguments...)
			n.Defined = d.file
			a.nodeDeclares[n.ID] = d
		} else if info.target != "" {
			a.problem("warning", fmt.Sprintf("%s (imported as %q) has no declare %q", info.target, first, rest), s, s.rng(b.NamePos.Offset(), b.NamePos.Offset()+len(name)), n.ID)
		}
		return
	}
	n.Origin = OriginUnknown
	a.problem("warning", fmt.Sprintf("unknown component %q (not in the Alloy %s catalog, not declared in this directory)", name, catalog.AlloyVersion), s, s.rng(b.NamePos.Offset(), b.NamePos.Offset()+len(name)), n.ID)
}

func (a *analyzer) checkRequired(fields []catalog.Field, b *ast.BlockStmt, n *Node, s *source) {
	body := b.Body
	have := map[string]bool{}
	for _, st := range body {
		switch x := st.(type) {
		case *ast.AttributeStmt:
			have[x.Name.Name] = true
		case *ast.BlockStmt:
			have[x.GetBlockName()] = true
		}
	}
	for _, f := range fields {
		if f.Optional || (f.Kind != "attr" && f.Kind != "block") || have[f.Name] {
			continue
		}
		p := Problem{Severity: "error", Message: fmt.Sprintf("missing required %s %q", map[string]string{"attr": "attribute", "block": "block"}[f.Kind], f.Name), File: s.path, Range: n.Range, Node: n.ID}
		if f.Kind == "attr" && strings.HasPrefix(f.Type, "[]") && catalog.IsReceiverType(f.Type) {
			// An empty list of receivers is valid (and what a new component starts with).
			// The same in the code panel: right after the block's {.
			at := s.rng(b.LCurlyPos.Offset()+1, b.LCurlyPos.Offset()+1)
			p.Fix = &Fix{Label: fmt.Sprintf("Add %s = []", f.Name), Name: f.Name, Value: "[]",
				Edit: &TextEdit{From: at.From, To: at.To, Text: "\n\t" + f.Name + " = []\n"}}
		}
		a.problemsLater = append(a.problemsLater, p)
	}
}

// body converts a block body into attributes and nested blocks.
func (a *analyzer) body(body ast.Body, s *source) ([]Attr, []Block) {
	attrs, blocks := []Attr{}, []Block{}
	count := map[string]int{}
	for _, st := range body {
		switch x := st.(type) {
		case *ast.AttributeStmt:
			attr := Attr{
				Name:  x.Name.Name,
				Kind:  valueKind(x.Value),
				Text:  s.text(x.Value),
				Refs:  mentions(x.Value), // candidates; resolveScope keeps the ones that resolve
				Range: s.rng(x.Name.NamePos.Offset(), ast.EndPos(x.Value).Offset()+1),
			}
			attr.Shape, attr.Entries = entries(x.Value, s)
			attrs = append(attrs, attr)
		case *ast.BlockStmt:
			name := x.GetBlockName()
			blk := Block{
				Name:    name,
				Label:   x.Label,
				Index:   count[name],
				Range:   s.rng(x.NamePos.Offset(), x.RCurlyPos.Offset()+1),
				Comment: s.leadingComment(x.NamePos.Offset()),
			}
			count[name]++
			blk.Attrs, blk.Blocks = a.body(x.Body, s)
			blocks = append(blocks, blk)
		}
	}
	return attrs, blocks
}

// valueKind is the syntactic kind; refs is confirmed (or downgraded to expr)
// once references are resolved.
func valueKind(e ast.Expr) string {
	if isLiteral(e) {
		return AttrValue
	}
	if _, ok := refPath(e); ok {
		return AttrRefs
	}
	if arr, ok := e.(*ast.ArrayExpr); ok && len(arr.Elements) > 0 {
		for _, el := range arr.Elements {
			if _, ok := refPath(el); !ok {
				return AttrExpr
			}
		}
		return AttrRefs
	}
	return AttrExpr
}

func isLiteral(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.LiteralExpr:
		return true
	case *ast.UnaryExpr:
		return isLiteral(x.Value)
	case *ast.ArrayExpr:
		for _, el := range x.Elements {
			if !isLiteral(el) {
				return false
			}
		}
		return true
	case *ast.ObjectExpr:
		for _, f := range x.Fields {
			if !isLiteral(f.Value) {
				return false
			}
		}
		return true
	}
	return false
}

// refPath returns the dotted path of a plain reference like
// loki.write.default.receiver.
func refPath(e ast.Expr) (string, bool) {
	switch x := e.(type) {
	case *ast.IdentifierExpr:
		return x.Ident.Name, true
	case *ast.AccessExpr:
		if p, ok := refPath(x.Value); ok {
			return p + "." + x.Name.Name, true
		}
	}
	return "", false
}

// mentions returns every reference path inside an expression, except the
// names of called functions.
func mentions(e ast.Expr) []string {
	var out []string
	var walk func(ast.Expr)
	walk = func(e ast.Expr) {
		switch x := e.(type) {
		case *ast.IdentifierExpr, *ast.AccessExpr:
			if p, ok := refPath(x); ok {
				out = append(out, p)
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
	walk(e)
	return out
}
