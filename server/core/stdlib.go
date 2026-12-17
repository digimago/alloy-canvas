package core

import (
	"fmt"
	"sort"

	"github.com/grafana/alloy/syntax/ast"
)

// deprecatedStdlib maps Alloy's deprecated standard library names to the
// namespaced ones. Each pair is the same function under a new name (see
// DeprecatedIdentifiers in the syntax package), so renaming never changes
// what a config does. TestDeprecatedStdlibMatchesAlloy keeps this in step.
var deprecatedStdlib = map[string]string{
	"env":           "sys.env",
	"nonsensitive":  "convert.nonsensitive",
	"concat":        "array.concat",
	"json_decode":   "encoding.from_json",
	"yaml_decode":   "encoding.from_yaml",
	"base64_decode": "encoding.from_base64",
	"format":        "string.format",
	"join":          "string.join",
	"replace":       "string.replace",
	"split":         "string.split",
	"to_lower":      "string.to_lower",
	"to_upper":      "string.to_upper",
	"trim":          "string.trim",
	"trim_prefix":   "string.trim_prefix",
	"trim_suffix":   "string.trim_suffix",
	"trim_space":    "string.trim_space",
}

// ProblemDeprecatedStdlib is the code of a warning about an old function name.
const ProblemDeprecatedStdlib = "deprecated-stdlib"

// stdlibCall is a call of a deprecated function: the name's byte span.
type stdlibCall struct {
	Old, New string
	From, To int
}

type callFinder struct{ out *[]stdlibCall }

func (v callFinder) Visit(n ast.Node) ast.Visitor {
	if c, ok := n.(*ast.CallExpr); ok {
		if id, ok := c.Value.(*ast.IdentifierExpr); ok {
			if repl, ok := deprecatedStdlib[id.Ident.Name]; ok {
				from := id.Ident.NamePos.Offset()
				*v.out = append(*v.out, stdlibCall{Old: id.Ident.Name, New: repl, From: from, To: from + len(id.Ident.Name)})
			}
		}
	}
	return v
}

// deprecatedCalls finds the calls of deprecated functions under n, in order.
func deprecatedCalls(n ast.Node) []stdlibCall {
	var out []stdlibCall
	ast.Walk(callFinder{&out}, n)
	sort.Slice(out, func(i, j int) bool { return out[i].From < out[j].From })
	return out
}

func deprecationMessage(c stdlibCall) string {
	return fmt.Sprintf("%s is an old name for %s: Alloy still runs it, but it is deprecated and may be removed. Same function, new name.", c.Old, c.New)
}

// renameCalls replaces the deprecated names in src[from:to] (byte offsets).
func renameCalls(src []byte, calls []stdlibCall, from, to int) ([]byte, int) {
	out := src
	n := 0
	for i := len(calls) - 1; i >= 0; i-- {
		c := calls[i]
		if c.From < from || c.To > to {
			continue
		}
		out = replace(out, c.From, c.To, c.New)
		n++
	}
	return out, n
}
