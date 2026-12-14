package core

import (
	"sort"
	"strings"
)

// Reference is a block in another file that uses what a delete removes: an
// import that loads it, or a component made from one of its declares.
type Reference struct {
	File string `json:"file"`
	Node string `json:"node"`
	Name string `json:"name"` // as written: import.file "modules", modules.pipeline "default"
	Why  string `json:"why"`
}

// references finds the blocks outside rel (whose .alloy files are gone) that
// use it. With apply, it also returns the files with those blocks removed,
// and with every reference to their exports (forward_to entries and the like).
func (p *Project) references(rel string, gone []string, apply bool) ([]Reference, map[string][]byte, error) {
	files, err := p.readAll()
	if err != nil {
		return nil, nil, err
	}
	isGone := map[string]bool{}
	for _, f := range gone {
		isGone[f] = true
	}
	var show []string
	for f := range files {
		if !isGone[f] {
			show = append(show, f)
		}
	}
	sort.Strings(show)
	m := AnalyzeWith(files, show, ".", p.analyzeOptions())

	under := func(t string) bool { return t == rel || strings.HasPrefix(t, rel+"/") }
	var imports, uses []Reference
	for _, n := range m.Nodes {
		if isGone[n.File] {
			continue
		}
		name := n.Component + ` "` + n.Label + `"`
		if n.Label == "" {
			name = n.Component
		}
		switch {
		case n.Kind == KindImport && n.Target != "" && under(n.Target):
			imports = append(imports, Reference{File: n.File, Node: n.ID, Name: name, Why: "loads " + n.Target})
		case n.Kind == KindComponent && (n.Origin == OriginCustom || n.Origin == OriginImported) && isGone[n.Defined]:
			uses = append(uses, Reference{File: n.File, Node: n.ID, Name: name, Why: "is defined in " + n.Defined})
		}
	}
	// Components first: their removal also drops the references to them.
	refs := append(uses, imports...)
	if refs == nil {
		refs = []Reference{}
	}
	if !apply || len(refs) == 0 {
		return refs, nil, nil
	}
	ops := make([]Op, 0, len(refs))
	for _, r := range refs {
		ops = append(ops, Op{Op: "removeBlock", Node: r.Node, RemoveRefs: true})
	}
	work := map[string][]byte{}
	for f, b := range files {
		if !isGone[f] {
			work[f] = b
		}
	}
	changed, err := Apply(work, ops)
	if err != nil {
		return nil, nil, err
	}
	return refs, changed, nil
}
