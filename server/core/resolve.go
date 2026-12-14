package core

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/digimago/alloy-canvas/catalog"
)

// resolveScope turns the reference candidates of every attribute of every
// node in a scope into edges, and reports references that look like they
// point at a component but do not resolve.
func (a *analyzer) resolveScope(sc *scopeState) {
	for _, i := range sc.nodes {
		n := &a.model.Nodes[i]
		a.resolveAttrs(sc, n, n.Attrs, "", true)
		a.resolveBlocks(sc, n, n.Blocks, "")
	}
}

func (a *analyzer) resolveBlocks(sc *scopeState, n *Node, blocks []Block, prefix string) {
	for bi := range blocks {
		b := &blocks[bi]
		p := fmt.Sprintf("%s%s[%d].", prefix, b.Name, b.Index)
		a.resolveAttrs(sc, n, b.Attrs, p, false)
		a.resolveBlocks(sc, n, b.Blocks, p)
	}
}

func (a *analyzer) resolveAttrs(sc *scopeState, n *Node, attrs []Attr, prefix string, topLevel bool) {
	for ai := range attrs {
		at := &attrs[ai]
		if at.Kind == AttrValue {
			at.Refs = nil
			continue
		}
		var resolved []string
		all := true
		for idx, p := range at.Refs {
			target, export, ok := a.lookup(sc, p)
			if !ok {
				all = false
				if a.looksLikeComponentRef(sc, p) {
					a.problem("error", fmt.Sprintf("%s: %q does not refer to a component in this scope", prefix+at.Name, p), sc.src, at.Range, n.ID)
				}
				continue
			}
			resolved = append(resolved, p)
			holderAttrType := ""
			if topLevel {
				holderAttrType = a.argType(n, at.Name)
			}
			push := a.isPush(sc, target, export, holderAttrType, at.Name)
			e := Edge{
				Holder:   n.ID,
				Attr:     prefix + at.Name,
				Index:    idx,
				Exporter: target,
				Export:   export,
				Push:     push,
				Expr:     at.Kind == AttrExpr,
			}
			holderHandle, exportHandle := "attr:"+e.Attr, "export:"+export
			if push {
				e.Source, e.SourceHandle, e.Target, e.TargetHandle = n.ID, holderHandle, target, exportHandle
			} else {
				e.Source, e.SourceHandle, e.Target, e.TargetHandle = target, exportHandle, n.ID, holderHandle
			}
			e.ID = fmt.Sprintf("%s|%s|%d", n.ID, e.Attr, idx)
			a.model.Edges = append(a.model.Edges, e)
			a.noteExport(target, export)
		}
		if at.Kind == AttrRefs && !all {
			at.Kind = AttrExpr // e.g. constants.hostname: a path, but not a component
		}
		at.Refs = resolved
	}
}

// lookup resolves a dotted reference path in a scope to (node ID, export).
func (a *analyzer) lookup(sc *scopeState, p string) (string, string, bool) {
	parts := strings.Split(p, ".")
	for k := 1; k+1 < len(parts); k++ {
		ref := strings.Join(parts[:k+1], ".")
		if id, ok := sc.refs[ref]; ok {
			return id, parts[k+1], true
		}
	}
	return "", "", false
}

// looksLikeComponentRef reports whether an unresolved path starts like a
// component reference (so it is a dangling reference, not a stdlib value
// like sys.env or constants.hostname).
func (a *analyzer) looksLikeComponentRef(sc *scopeState, p string) bool {
	first, _, _ := strings.Cut(p, ".")
	if first == "argument" || sc.imports[first] != nil || a.declares[sc.ns][first] != nil {
		return strings.Count(p, ".") >= 2
	}
	for _, name := range catalog.Names() {
		if strings.HasPrefix(p, name+".") {
			return true
		}
	}
	return false
}

func (a *analyzer) nodeByID(id string) *Node {
	for i := range a.model.Nodes {
		if a.model.Nodes[i].ID == id {
			return &a.model.Nodes[i]
		}
	}
	return nil
}

// noteExport adds an export seen in a reference to a node whose exports are
// not known up front (imported components).
func (a *analyzer) noteExport(id, export string) {
	n := a.nodeByID(id)
	if n == nil {
		return
	}
	if slices.Contains(n.Exports, export) {
		return
	}
	n.Exports = append(n.Exports, export)
}

// argType is the catalog Go type of a builtin component's top-level argument.
func (a *analyzer) argType(n *Node, attr string) string {
	if n.Origin != OriginBuiltin {
		return ""
	}
	if f := catalog.Get(n.Component).Arg(attr); f != nil {
		return f.Type
	}
	return ""
}

// isPush decides the data direction of a reference: the exported value's
// type if known, else the type of the attribute holding it, else names.
func (a *analyzer) isPush(sc *scopeState, target, export, holderAttrType, attr string) bool {
	if t := a.exportType(sc.ns, a.nodeByID(target), export, 0); t != "" {
		return catalog.IsReceiverType(t)
	}
	if holderAttrType != "" {
		return catalog.IsReceiverType(holderAttrType)
	}
	return catalog.IsReceiverName(export) || catalog.IsReceiverName(attr)
}

// exportType returns the Go type of a node's export, following custom
// components to the builtin export their export block refers to.
func (a *analyzer) exportType(ns string, n *Node, export string, depth int) string {
	if n == nil || depth > 8 {
		return ""
	}
	switch n.Origin {
	case OriginBuiltin:
		if f := catalog.Get(n.Component).Export(export); f != nil {
			return f.Type
		}
	case OriginCustom:
		if d := a.declares[ns][n.Component]; d != nil {
			return a.pathType(ns, d.exportRefs[export], depth+1)
		}
	case OriginImported:
		if d := a.nodeDeclares[n.ID]; d != nil {
			return a.pathType(path.Dir(d.file), d.exportRefs[export], depth+1)
		}
	}
	return ""
}

// pathType returns the type of the export a reference path points at, using
// only component names (no scope), for tracing custom components.
func (a *analyzer) pathType(ns, p string, depth int) string {
	if p == "" || depth > 8 {
		return ""
	}
	parts := strings.Split(p, ".")
	for k := 1; k+1 < len(parts); k++ {
		name, export := strings.Join(parts[:k], "."), parts[k+1]
		if c := catalog.Get(name); c != nil {
			if f := c.Export(export); f != nil {
				return f.Type
			}
			return ""
		}
		if d := a.declares[ns][name]; d != nil {
			return a.pathType(ns, d.exportRefs[export], depth+1)
		}
	}
	return ""
}
