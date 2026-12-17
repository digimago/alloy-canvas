package core

// Relabel rules (rule blocks of loki.relabel, discovery.relabel,
// prometheus.relabel and 17 more): what each action does and uses, and the
// checks Alloy makes when it starts a component. `alloy validate` does not
// make them (an empty rule passes it), so a broken rule would only show
// when Alloy runs. Mirrors Config.Validate in Alloy v1.22.1's
// internal/component/common/relabel/relabel.go.

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/digimago/alloy-canvas/catalog"
	"github.com/grafana/alloy/syntax/ast"
	"github.com/grafana/alloy/syntax/token"
)

const ProblemRelabelRule = "relabel-rule"

// RelabelAction describes one action of a relabel rule.
type RelabelAction struct {
	Name string `json:"name"`
	// Doc says what the action does, in one line.
	Doc string `json:"doc"`
	// Uses lists the fields the action reads; others are left out of the editor.
	Uses []string `json:"uses"`
	// Needs lists the fields that must be set.
	Needs []string `json:"needs,omitempty"`
}

var (
	joined   = []string{"source_labels", "separator"}
	relabelD = map[string]string{"separator": ";", "regex": "(.*)", "replacement": "$1", "target_label": "", "modulus": "0"}
)

// RelabelActions lists every action, in the order of Alloy's docs.
var RelabelActions = []RelabelAction{
	{Name: "replace", Doc: "Matches regex against the joined source_labels and writes replacement to target_label. With no match nothing changes.",
		Uses: append(joined[:2:2], "regex", "target_label", "replacement"), Needs: []string{"target_label"}},
	{Name: "keep", Doc: "Keeps only what matches: drops it when regex does not match the joined source_labels.",
		Uses: append(joined[:2:2], "regex")},
	{Name: "drop", Doc: "Drops it when regex matches the joined source_labels.",
		Uses: append(joined[:2:2], "regex")},
	{Name: "hashmod", Doc: "Writes a hash of the joined source_labels, modulo modulus, to target_label: for sharding.",
		Uses: append(joined[:2:2], "target_label", "modulus"), Needs: []string{"target_label", "modulus"}},
	{Name: "labelmap", Doc: "Copies every label whose name matches regex to a label named by replacement ($1, ${1}: groups of the regex).",
		Uses: []string{"regex", "replacement"}},
	{Name: "labeldrop", Doc: "Removes every label whose name matches regex.",
		Uses: []string{"regex"}},
	{Name: "labelkeep", Doc: "Removes every label whose name does not match regex.",
		Uses: []string{"regex"}},
	{Name: "lowercase", Doc: "Writes the joined source_labels in lower case to target_label.",
		Uses: append(joined[:2:2], "target_label"), Needs: []string{"target_label"}},
	{Name: "uppercase", Doc: "Writes the joined source_labels in upper case to target_label.",
		Uses: append(joined[:2:2], "target_label"), Needs: []string{"target_label"}},
	{Name: "keepequal", Doc: "Keeps it only when the source_labels equal target_label.",
		Uses: []string{"source_labels", "target_label"}, Needs: []string{"target_label"}},
	{Name: "dropequal", Doc: "Drops it when the source_labels equal target_label.",
		Uses: []string{"source_labels", "target_label"}, Needs: []string{"target_label"}},
}

func relabelAction(name string) *RelabelAction {
	for i := range RelabelActions {
		if RelabelActions[i].Name == name {
			return &RelabelActions[i]
		}
	}
	return nil
}

// relabelTarget is what Alloy accepts as a target_label with $ groups (replace)
// and as a labelmap replacement.
var relabelTarget = regexp.MustCompile(`^(?:(?:[a-zA-Z_]|\$(?:\{\w+\}|\w+))+\w*)+$`)

const startFails = " Check lets this pass, but the component fails when Alloy starts it."

// relabelRules checks the relabel rules among fields (a component's arguments
// or a block's fields) in body.
func (a *analyzer) relabelRules(fields []catalog.Field, body ast.Body, n *Node, s *source) {
	byName := map[string]catalog.Field{}
	for _, f := range fields {
		if f.Kind == "block" {
			byName[f.Name] = f
		}
	}
	for _, st := range body {
		b, ok := st.(*ast.BlockStmt)
		if !ok {
			continue
		}
		f, ok := byName[b.GetBlockName()]
		if !ok {
			continue
		}
		if strings.HasSuffix(f.Type, "relabel.Config") {
			for _, p := range checkRule(b, s) {
				p.Node = n.ID
				a.problemsLater = append(a.problemsLater, p)
			}
		} else {
			a.relabelRules(f.Fields, b.Body, n, s)
		}
	}
}

// ruleValue is an attribute of a rule: its text when Alloy's value is known
// without evaluating (a literal), and where it is.
type ruleValue struct {
	set, known bool
	text       string
	isList     bool
	node       ast.Node
}

func ruleValues(b *ast.BlockStmt) map[string]ruleValue {
	out := map[string]ruleValue{}
	for _, st := range b.Body {
		at, ok := st.(*ast.AttributeStmt)
		if !ok {
			continue
		}
		v := ruleValue{set: true, node: at.Value}
		switch x := at.Value.(type) {
		case *ast.LiteralExpr:
			switch x.Kind {
			case token.STRING:
				if t, err := strconv.Unquote(x.Value); err == nil {
					v.known, v.text = true, t
				}
			case token.NUMBER:
				v.known, v.text = true, x.Value
			}
		case *ast.ArrayExpr:
			v.known, v.isList = true, true
		}
		out[at.Name.Name] = v
	}
	return out
}

// checkRule returns what Alloy would refuse about one rule block.
func checkRule(b *ast.BlockStmt, s *source) []Problem {
	vals := ruleValues(b)
	var out []Problem
	where := func(name string) Range {
		if v, ok := vals[name]; ok {
			return s.rng(ast.StartPos(v.node).Offset(), ast.EndPos(v.node).Offset()+1)
		}
		return s.rng(b.NamePos.Offset(), b.NamePos.Offset()+len(b.GetBlockName()))
	}
	add := func(at, msg string) {
		out = append(out, Problem{Severity: "error", Message: msg + startFails, File: s.path, Range: where(at), Code: ProblemRelabelRule})
	}
	// differs: set to something other than Alloy's default (unknown values are given the benefit of the doubt).
	differs := func(name string) bool {
		v := vals[name]
		if !v.set || !v.known {
			return false
		}
		if v.isList {
			return true // source_labels set at all, even [], counts for Alloy
		}
		return v.text != relabelD[name]
	}

	act := vals["action"]
	if act.set && !act.known {
		return nil // computed: nothing to say before it runs
	}
	name := "replace"
	if act.set {
		name = act.text
	}
	ra := relabelAction(name)
	if ra == nil {
		names := make([]string, len(RelabelActions))
		for i, x := range RelabelActions {
			names[i] = x.Name
		}
		add("action", fmt.Sprintf("%q is not a relabel action. Use one of: %s.", name, strings.Join(names, ", ")))
		return out
	}

	if name == "hashmod" {
		if m := vals["modulus"]; !m.set || (m.known && m.text == "0") {
			add("modulus", "hashmod needs modulus: the number of buckets to hash into, more than 0.")
		}
	}
	tl := vals["target_label"]
	needsTarget := false
	for _, n := range ra.Needs {
		needsTarget = needsTarget || n == "target_label"
	}
	if needsTarget && (!tl.set || (tl.known && tl.text == "")) {
		if !act.set {
			add("target_label", "An empty rule does a replace, which needs target_label: the label to write to. Choose an action, or set target_label.")
		} else {
			add("target_label", fmt.Sprintf("%s needs target_label: the label to write the result to.", name))
		}
	} else if tl.known && tl.text != "" && name == "replace" && strings.Contains(tl.text, "$") && !relabelTarget.MatchString(tl.text) {
		add("target_label", fmt.Sprintf("%q is not a valid target_label: use letters, digits and _, with $1 or ${1} for groups of the regex.", tl.text))
	}
	switch name {
	case "lowercase", "uppercase", "keepequal", "dropequal":
		if differs("replacement") {
			add("replacement", fmt.Sprintf("%s does not use replacement: remove it.", name))
		}
	case "labelmap":
		if r := vals["replacement"]; r.known && !relabelTarget.MatchString(orDefault(r, "$1")) {
			add("replacement", fmt.Sprintf("%q is not a valid replacement for labelmap: it becomes a label name, so use letters, digits and _, with $1 or ${1} for groups of the regex.", r.text))
		}
	}
	var extra []string
	switch name {
	case "labeldrop", "labelkeep":
		for _, f := range []string{"source_labels", "target_label", "modulus", "separator", "replacement"} {
			if differs(f) {
				extra = append(extra, f)
			}
		}
		if len(extra) > 0 {
			add(extra[0], fmt.Sprintf("%s only uses regex (the label names): remove %s.", name, strings.Join(extra, ", ")))
		}
	case "keepequal", "dropequal":
		for _, f := range []string{"regex", "modulus", "separator"} {
			if differs(f) {
				extra = append(extra, f)
			}
		}
		if len(extra) > 0 {
			add(extra[0], fmt.Sprintf("%s only uses source_labels and target_label: remove %s.", name, strings.Join(extra, ", ")))
		}
	}
	return out
}

func orDefault(v ruleValue, d string) string {
	if v.set {
		return v.text
	}
	return d
}
