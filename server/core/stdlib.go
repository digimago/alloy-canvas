package core

import (
	"fmt"
	"sort"
	"strings"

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

// StdlibFunc describes a function of Alloy's standard library, for hints
// and (later) completion. Checked against Alloy by TestStdlibTable.
type StdlibFunc struct {
	Name string `json:"name"`
	// Params names the arguments; a last name ending in "..." takes any number.
	Params []string `json:"params"`
	// List is set when the function returns a list.
	List bool   `json:"list,omitempty"`
	Doc  string `json:"doc"`
	// Example is a working call, used by the test.
	Example string `json:"example"`
	// Deprecated is the new name, for an old one.
	Deprecated string `json:"deprecated,omitempty"`
	// Experimental functions need --stability.level=experimental.
	Experimental bool `json:"experimental,omitempty"`
}

// Stdlib is Alloy's standard library (v1.22), namespaced names first.
var Stdlib = func() []StdlibFunc {
	fs := []StdlibFunc{
		{Name: "string.format", Params: []string{"format", "values..."}, Doc: "Formats values like Go's fmt.Sprintf: %s text, %d number, %v any.", Example: `("%s-%d", "a", 1)`},
		{Name: "string.join", Params: []string{"list", "separator"}, Doc: "Joins a list of strings with a separator.", Example: `(["a", "b"], ",")`},
		{Name: "string.replace", Params: []string{"text", "old", "new"}, Doc: "Replaces every occurrence of old with new.", Example: `("aXb", "X", "-")`},
		{Name: "string.split", Params: []string{"text", "separator"}, List: true, Doc: "Splits text at each separator into a list of strings.", Example: `("a,b", ",")`},
		{Name: "string.to_lower", Params: []string{"text"}, Doc: "Lower-cases text.", Example: `("AB")`},
		{Name: "string.to_upper", Params: []string{"text"}, Doc: "Upper-cases text.", Example: `("ab")`},
		{Name: "string.trim", Params: []string{"text", "cutset"}, Doc: "Removes the characters in cutset from both ends.", Example: `("xax", "x")`},
		{Name: "string.trim_prefix", Params: []string{"text", "prefix"}, Doc: "Removes a prefix, if present.", Example: `("xa", "x")`},
		{Name: "string.trim_suffix", Params: []string{"text", "suffix"}, Doc: "Removes a suffix, if present.", Example: `("ax", "x")`},
		{Name: "string.trim_space", Params: []string{"text"}, Doc: "Removes white space from both ends.", Example: `(" a ")`},
		{Name: "sys.env", Params: []string{"name"}, Doc: "The value of an environment variable, or \"\" when it is not set.", Example: `("HOME")`},
		{Name: "array.concat", Params: []string{"lists..."}, List: true, Doc: "Joins lists into one list.", Example: `([1], [2])`},
		{Name: "array.combine_maps", Params: []string{"left", "right", "keys"}, List: true, Experimental: true, Doc: "Merges two lists of maps on matching keys.", Example: `([{"a" = 1, "b" = 2}], [{"a" = 1, "c" = 3}], ["a"])`},
		{Name: "array.group_by", Params: []string{"list", "key", "drop_missing"}, List: true, Experimental: true, Doc: "Groups a list of maps by the value of a key.", Example: `([{"a" = "x"}, {"a" = "x"}], "a", true)`},
		{Name: "encoding.from_json", Params: []string{"text"}, Doc: "Decodes JSON text.", Example: `("{\"a\": 1}")`},
		{Name: "encoding.from_yaml", Params: []string{"text"}, Doc: "Decodes YAML text.", Example: `("a: 1")`},
		{Name: "encoding.from_base64", Params: []string{"text"}, Doc: "Decodes base64 text.", Example: `("YQ==")`},
		{Name: "encoding.from_URLbase64", Params: []string{"text"}, Doc: "Decodes URL-safe base64 text.", Example: `("YQ==")`},
		{Name: "encoding.to_json", Params: []string{"value"}, Doc: "Encodes a value as JSON text.", Example: `({"a" = 1})`},
		{Name: "encoding.to_base64", Params: []string{"text"}, Doc: "Encodes text as base64.", Example: `("a")`},
		{Name: "encoding.to_URLbase64", Params: []string{"text"}, Doc: "Encodes text as URL-safe base64.", Example: `("a")`},
		{Name: "encoding.url_encode", Params: []string{"text"}, Doc: "Escapes text for use in a URL query.", Example: `("a b")`},
		{Name: "encoding.url_decode", Params: []string{"text"}, Doc: "Undoes URL escaping.", Example: `("a%20b")`},
		{Name: "convert.nonsensitive", Params: []string{"secret"}, Doc: "Turns a secret into plain text (it then shows in the UI and logs).", Example: `("x")`},
		{Name: "file.path_join", Params: []string{"parts..."}, Doc: "Joins path parts with the OS separator.", Example: `("a", "b")`},
		{Name: "coalesce", Params: []string{"values..."}, Doc: "The first value that is not empty (\"\", 0, [], {} or null).", Example: `("", "b")`},
		{Name: "json_path", Params: []string{"json", "path"}, List: true, Doc: "Looks up values in JSON text with a JSONPath; always a list.", Example: `("{\"a\": 1}", ".a")`},
	}
	byName := map[string]StdlibFunc{}
	for _, f := range fs {
		byName[f.Name] = f
	}
	for _, old := range sortedKeysOf(deprecatedStdlib) {
		f := byName[deprecatedStdlib[old]]
		f.Name, f.Deprecated = old, deprecatedStdlib[old]
		fs = append(fs, f)
	}
	return fs
}()

var stdlibByName = func() map[string]StdlibFunc {
	m := map[string]StdlibFunc{}
	for _, f := range Stdlib {
		m[f.Name] = f
	}
	return m
}()

func sortedKeysOf(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// minArgs and maxArgs are the number of arguments a function takes (max -1: any).
func (f StdlibFunc) minArgs() int {
	if n := len(f.Params); n > 0 && strings.HasSuffix(f.Params[n-1], "...") {
		return n - 1
	}
	return len(f.Params)
}

func (f StdlibFunc) maxArgs() int {
	if n := len(f.Params); n > 0 && strings.HasSuffix(f.Params[n-1], "...") {
		return -1
	}
	return len(f.Params)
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
	return fmt.Sprintf("You're using a deprecated function: %s. Change it to %s for future compatibility. Same function, new name.", c.Old, c.New)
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
