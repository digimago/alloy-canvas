package core

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// maxChain is the most loki.process blocks one run follows.
const maxChain = 12

// chainBlock is one loki.process block of a run and where its data comes from.
type chainBlock struct {
	node  Node
	text  string
	from  []int    // indexes of the blocks that forward to it (none for the first)
	next  []string // where it sends to besides loki.process blocks of the run
	scope string   // for messages
}

// runChain finds the loki.process block id in the project as shown at rel,
// and the loki.process blocks its forward_to leads to, following module
// instances (custom and imported components) in and out.
//
// id is a node of the normal view (a file or a declare) or of the expanded
// view (instance»…»node). A block inside a module definition is followed from
// that module's scope: where its own forward_to argument leads depends on the
// file that uses the module, so the chain ends there.
func (p *Project) runChain(rel, id string) ([]chainBlock, error) {
	relClean, show, err := p.shown(rel)
	if err != nil {
		return nil, err
	}
	files, err := p.readAll()
	if err != nil {
		return nil, err
	}
	full := AnalyzeWith(files, sortedKeys(files), relClean, p.analyzeOptions())
	var m *Model
	if strings.Contains(id, ExpandSep) {
		m = expandModel(full, show)
	} else {
		var start *Node
		for i := range full.Nodes {
			if full.Nodes[i].ID == id {
				start = &full.Nodes[i]
			}
		}
		if start == nil {
			return nil, &EditError{Msg: "the block is no longer in the project"}
		}
		m = expandRoots(full, []string{start.Scope})
	}
	nodes := map[string]Node{}
	for _, n := range m.Nodes {
		nodes[n.ID] = n
	}
	fullNodes := map[string]Node{}
	for _, n := range full.Nodes {
		fullNodes[n.ID] = n
	}
	texts := map[string]string{}
	for _, f := range m.Files {
		texts[f.Path] = f.Text
	}
	for _, f := range full.Files {
		if _, ok := texts[f.Path]; !ok {
			texts[f.Path] = f.Text
		}
	}

	first, ok := nodes[id]
	if !ok || first.Component != "loki.process" || first.Kind != KindComponent {
		return nil, &EditError{Msg: "only a loki.process block can be run"}
	}
	var chain []chainBlock
	index := map[string]int{}
	add := func(n Node) (int, error) {
		if i, ok := index[n.ID]; ok {
			return i, nil
		}
		if len(chain) == maxChain {
			return -1, nil
		}
		text, err := sliceUTF16(texts[n.File], n.Range.From, n.Range.To)
		if err != nil {
			return -1, fmt.Errorf("%s: %w", n.File, err)
		}
		index[n.ID] = len(chain)
		chain = append(chain, chainBlock{node: n, text: text, scope: n.Scope})
		return len(chain) - 1, nil
	}
	if _, err := add(first); err != nil {
		return nil, err
	}
	for i := 0; i < len(chain); i++ {
		cur := chain[i].node.ID
		found := false
		for _, e := range m.Edges {
			if e.Source != cur || !e.Push {
				continue
			}
			found = true
			to, ok := nodes[e.Target]
			if !ok {
				continue
			}
			if to.Component == "loki.process" && to.Kind == KindComponent {
				j, err := add(to)
				if err != nil {
					return nil, err
				}
				if j < 0 {
					chain[i].next = append(chain[i].next, fmt.Sprintf("%s (not followed: a run follows at most %d blocks)", refName(to), maxChain))
				} else if !containsInt(chain[j].from, i) {
					chain[j].from = append(chain[j].from, i)
				}
				continue
			}
			chain[i].next = append(chain[i].next, refName(to)+" in "+to.File)
		}
		if !found {
			// Nothing in this view: say where forward_to points instead.
			orig := cur[strings.LastIndex(cur, ExpandSep)+1:]
			for _, e := range full.Edges {
				if e.Source != orig || !e.Push {
					continue
				}
				to := fullNodes[e.Target]
				switch to.Kind {
				case KindArgument:
					chain[i].next = append(chain[i].next, fmt.Sprintf("argument %q of the module: where it goes depends on the file that uses the module (open that file, or Expand, to follow it)", to.Label))
				default:
					chain[i].next = append(chain[i].next, refName(to)+" in "+to.File)
				}
			}
		}
	}
	return chain, nil
}

func refName(n Node) string {
	if n.Label == "" {
		return n.Component
	}
	return fmt.Sprintf("%s %q", n.Component, n.Label)
}

func containsInt(s []int, v int) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// sliceUTF16 returns text[from:to] where from and to count UTF-16 units.
func sliceUTF16(text string, from, to int) (string, error) {
	b0, b1, u := -1, -1, 0
	for i := 0; i <= len(text); {
		if u == from && b0 < 0 {
			b0 = i
		}
		if u == to {
			b1 = i
			break
		}
		if i == len(text) {
			break
		}
		r, size := utf8.DecodeRuneInString(text[i:])
		if r >= 0x10000 {
			u += 2
		} else {
			u++
		}
		i += size
	}
	if b0 < 0 || b1 < b0 {
		return "", fmt.Errorf("the block's range %d–%d is not in the file", from, to)
	}
	return text[b0:b1], nil
}
