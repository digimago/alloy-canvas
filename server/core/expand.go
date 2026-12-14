package core

import (
	"slices"
	"strings"
)

// ExpandSep joins an instance's node ID and the ID of a node inside it.
const ExpandSep = "»"

// maxExpandDepth limits how deep module instances are opened up.
const maxExpandDepth = 8

// expandModel turns a model of every project file into the pipeline the
// shown files run: their top-level blocks, where each instance of a declare
// (custom or imported) becomes a box holding a copy of the declare's blocks.
// Arguments and exports are passed through: an edge into an instance's
// argument is joined with the edges out of that argument inside it, so data
// is drawn from the real source to the real destination. Declare
// definitions and import blocks are left out: they do not run by themselves.
func expandModel(full *Model, show []string) *Model {
	roots := make([]string, len(show))
	for i, f := range show {
		roots[i] = "file:" + f
	}
	return expandRoots(full, roots)
}

// expandRoots expands from the given scopes: files, or a declare whose blocks
// should be run as they are (its own arguments are then left unconnected).
func expandRoots(full *Model, roots []string) *Model {
	out := &Model{
		Path: full.Path, Alloy: full.Alloy, Files: []File{}, Scopes: full.Scopes,
		Nodes: []Node{}, Edges: []Edge{}, Problems: []Problem{}, Declares: []Declare{}, Imports: []Import{},
		Layouts: map[string]Layout{}, ReadOnly: true,
	}
	inScope := map[string][]Node{}
	for _, n := range full.Nodes {
		inScope[n.Scope] = append(inScope[n.Scope], n)
	}
	edgesOf := map[string][]Edge{} // by the scope of the holder
	scopeOf := map[string]string{}
	for _, n := range full.Nodes {
		scopeOf[n.ID] = n.Scope
	}
	for _, e := range full.Edges {
		edgesOf[scopeOf[e.Holder]] = append(edgesOf[scopeOf[e.Holder]], e)
	}
	declScope := func(n Node) string {
		if n.Kind != KindComponent || n.Defined == "" || (n.Origin != OriginCustom && n.Origin != OriginImported) {
			return ""
		}
		name := n.Component[strings.LastIndex(n.Component, ".")+1:]
		found := ""
		for _, s := range full.Scopes {
			if s.Kind == KindDeclare && s.Name == name && s.File == n.Defined {
				if s.Parent == "file:"+n.Defined {
					return s.ID
				}
				found = s.ID
			}
		}
		return found
	}

	usedFiles := map[string]bool{}
	pass := map[string]bool{}     // argument and export nodes, joined away below
	inst := map[string]string{}   // instance box ID -> prefix of the nodes inside it
	instSc := map[string]string{} // instance box ID -> declare scope
	var edges []Edge
	copyEdges := func(sc, prefix string) {
		for _, e := range edgesOf[sc] {
			e.ID, e.Source, e.Target = prefix+e.ID, prefix+e.Source, prefix+e.Target
			e.Holder, e.Exporter = prefix+e.Holder, prefix+e.Exporter
			edges = append(edges, e)
		}
	}
	var place func(n Node, prefix, parent string, stack []string)
	place = func(n Node, prefix, parent string, stack []string) {
		c := n
		c.ID, c.Parent = prefix+n.ID, parent
		usedFiles[n.File] = true
		sc := declScope(n)
		if sc == "" || slices.Contains(stack, sc) || len(stack) >= maxExpandDepth {
			out.Nodes = append(out.Nodes, c)
			return
		}
		c.Kind = KindDeclare // drawn as a box
		out.Nodes = append(out.Nodes, c)
		inner := c.ID + ExpandSep
		inst[c.ID], instSc[c.ID] = inner, sc
		for _, ch := range inScope[sc] {
			switch ch.Kind {
			case KindArgument, KindExport:
				pass[inner+ch.ID] = true
			case KindComponent, KindConfig:
				place(ch, inner, c.ID, append(stack, sc))
			}
		}
		copyEdges(sc, inner)
	}
	for _, sc := range roots {
		for _, n := range inScope[sc] {
			if n.Kind == KindComponent || n.Kind == KindConfig {
				place(n, "", "", nil)
			}
		}
		copyEdges(sc, "")
	}

	// Point edges at an instance to the argument or export inside it.
	redirect := func(id, handle string) string {
		for range maxExpandDepth + 1 {
			prefix, ok := inst[id]
			if !ok {
				return id
			}
			kind, name, _ := strings.Cut(handle, ":")
			switch kind {
			case "attr":
				name, _, _ = strings.Cut(name, "[")
				id = prefix + instSc[id] + "/argument." + name
			case "export":
				id = prefix + instSc[id] + "/export." + name
			}
		}
		return id
	}
	for i := range edges {
		edges[i].Source = redirect(edges[i].Source, edges[i].SourceHandle)
		edges[i].Target = redirect(edges[i].Target, edges[i].TargetHandle)
	}

	// Join the edges through each argument and export.
	for p := range pass {
		var ins, outs, rest []Edge
		for _, e := range edges {
			switch {
			case e.Source == p && e.Target == p:
			case e.Target == p:
				ins = append(ins, e)
			case e.Source == p:
				outs = append(outs, e)
			default:
				rest = append(rest, e)
			}
		}
		for _, a := range ins {
			for _, b := range outs {
				j := b
				j.ID = a.ID + ExpandSep + b.ID
				j.Source, j.SourceHandle = a.Source, a.SourceHandle
				j.Expr = a.Expr || b.Expr
				if pass[j.Holder] {
					j.Holder, j.Attr = a.Holder, a.Attr
				}
				if pass[j.Exporter] {
					j.Exporter, j.Export = a.Exporter, a.Export
				}
				rest = append(rest, j)
			}
		}
		edges = rest
	}
	has := map[string]bool{}
	for _, n := range out.Nodes {
		has[n.ID] = true
	}
	for _, e := range edges {
		if has[e.Source] && has[e.Target] {
			out.Edges = append(out.Edges, e)
		}
	}
	for _, f := range full.Files {
		if usedFiles[f.Path] {
			out.Files = append(out.Files, f)
		}
	}
	return out
}
