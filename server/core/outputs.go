package core

import (
	"fmt"
	"strings"

	"github.com/digimago/alloy-canvas/catalog"
)

// ProblemNoOutput: a component with an empty forward_to that has no other
// way out, so what reaches it goes nowhere.
const ProblemNoOutput = "no-output"

// noOutputs warns about components whose forward_to is [] (valid, and what a
// new component starts with) when that leaves them without outputs:
//   - a source (loki.source.file): what it reads goes nowhere;
//   - something sends to them: what it sends is dropped there;
//   - nothing uses them at all.
//
// A component used only for its rules (loki.relabel's rules in
// loki.source.kafka's relabel_rules) needs the empty forward_to: no warning.
// Runs once all references are resolved; each file is its own scope, so
// these are all the references there are.
func (a *analyzer) noOutputs() {
	used := map[string]map[string]bool{} // exporter -> exports used
	for _, e := range a.model.Edges {
		if used[e.Exporter] == nil {
			used[e.Exporter] = map[string]bool{}
		}
		used[e.Exporter][e.Export] = true
	}
	for _, n := range a.model.Nodes {
		c := catalog.Get(n.Component)
		if c == nil || n.Kind != "component" {
			continue
		}
		for _, at := range n.Attrs {
			if strings.Join(strings.Fields(at.Text), "") != "[]" || !receiverList(c, at.Name) {
				continue
			}
			ref := n.Component + "." + n.Label
			var receivers, others []string
			passThrough := false // takes data in (a receiver), rather than reading it (a source)
			for _, ex := range c.Exports {
				if catalog.IsReceiverType(ex.Type) {
					passThrough = true
					if used[n.ID][ex.Name] {
						receivers = append(receivers, ex.Name)
					}
				} else if used[n.ID][ex.Name] {
					others = append(others, ex.Name)
				}
			}
			var msg string
			switch {
			case !passThrough:
				msg = fmt.Sprintf("%s is empty: what %s reads goes nowhere. Add where to send it.", at.Name, ref)
			case len(receivers) > 0:
				msg = fmt.Sprintf("%s is empty: what is sent to %s.%s is dropped here. Add where it should go.", at.Name, ref, receivers[0])
			case len(others) == 0:
				msg = fmt.Sprintf("%s is empty and nothing uses %s, so it has no outputs. Add where to send to", at.Name, ref)
				if hasExport(c, "rules") {
					msg += fmt.Sprintf(", or use its rules elsewhere (relabel_rules = %s.rules)", ref)
				}
				msg += "."
			default:
				continue // used for its rules (or another export): [] is how that is written
			}
			a.problemsLater = append(a.problemsLater, Problem{
				Severity: "warning", Message: msg, File: n.File, Range: at.Range, Node: n.ID, Code: ProblemNoOutput,
			})
		}
	}
}

// receiverList says whether name is a component argument that lists receivers (forward_to).
func receiverList(c *catalog.Component, name string) bool {
	for _, f := range c.Args {
		if f.Name == name && f.Kind == "attr" && strings.HasPrefix(f.Type, "[]") && catalog.IsReceiverType(f.Type) {
			return true
		}
	}
	return false
}

func hasExport(c *catalog.Component, name string) bool {
	for _, e := range c.Exports {
		if e.Name == name {
			return true
		}
	}
	return false
}
