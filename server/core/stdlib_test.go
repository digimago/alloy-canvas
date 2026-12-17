package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/grafana/alloy/syntax/parser"
	"github.com/grafana/alloy/syntax/vm"
)

// The table matches Alloy: every old name is deprecated there, and every new
// name gives the same result as the old one.
func TestDeprecatedStdlibMatchesAlloy(t *testing.T) {
	scope := vm.NewScope(nil)
	args := map[string]string{
		"env": `("HOME")`, "nonsensitive": `("x")`, "concat": `([1], [2])`,
		"json_decode": `("{\"a\": 1}")`, "yaml_decode": `("a: 1")`, "base64_decode": `("YQ==")`,
		"format": `("%s-%d", "a", 1)`, "join": `(["a", "b"], ",")`, "replace": `("aXb", "X", "-")`,
		"split": `("a,b", ",")`, "to_lower": `("AB")`, "to_upper": `("ab")`, "trim": `("xax", "x")`,
		"trim_prefix": `("xa", "x")`, "trim_suffix": `("ax", "x")`, "trim_space": `(" a ")`,
	}
	eval := func(src string) any {
		e, err := parser.ParseExpression(src)
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		var v any
		if err := vm.New(e).Evaluate(scope, &v); err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		return v
	}
	for old, repl := range deprecatedStdlib {
		if !scope.IsStdlibDeprecated(old) {
			t.Errorf("%s is not deprecated in Alloy", old)
		}
		a, ok := args[old]
		if !ok {
			t.Errorf("no test arguments for %s", old)
			continue
		}
		if got, want := eval(repl+a), eval(old+a); !equalValues(got, want) {
			t.Errorf("%s%s = %v, but %s%s = %v", repl, a, got, old, a, want)
		}
	}
}

func equalValues(a, b any) bool {
	return strings.TrimSpace(fmtValue(a)) == strings.TrimSpace(fmtValue(b))
}

func fmtValue(v any) string { return strings.ReplaceAll(strings.TrimSpace(sprint(v)), " ", "") }

const depSrc = `local.file_match "logs" {
	path_targets = [{
		"__path__" = split(sys.env("LOG_DIRS"), ",")[0],
		"job"      = to_lower(env("JOB")),
	}]
}

loki.process "p" {
	forward_to = []

	stage.static_labels {
		values = {env = string.to_lower(trim_space(env("ENV")))}
	}
}
`

func TestDeprecationWarnings(t *testing.T) {
	m := Analyze(map[string][]byte{"a.alloy": []byte(depSrc)}, []string{"a.alloy"}, "a.alloy")
	var got []string
	for _, p := range m.Problems {
		if p.Code != ProblemDeprecatedStdlib {
			continue
		}
		if p.Severity != "warning" || p.Fix == nil {
			t.Errorf("%+v: want a warning with a fix", p)
			continue
		}
		text := depSrc[p.Range.From:p.Range.To] // ASCII: UTF-16 offsets are byte offsets
		if text != p.Fix.Old {
			t.Errorf("range covers %q, want %q", text, p.Fix.Old)
		}
		got = append(got, p.Fix.Old+">"+p.Fix.New+"@"+p.Node[strings.LastIndex(p.Node, "/")+1:])
	}
	want := "split>string.split@local.file_match.logs to_lower>string.to_lower@local.file_match.logs env>sys.env@local.file_match.logs " +
		"trim_space>string.trim_space@loki.process.p env>sys.env@loki.process.p"
	if strings.Join(got, " ") != want {
		t.Errorf("got  %s\nwant %s", strings.Join(got, " "), want)
	}
}

func TestUpdateStdlib(t *testing.T) {
	file := map[string][]byte{"a.alloy": []byte(depSrc)}
	apply := func(op Op) string {
		t.Helper()
		out, err := Apply(file, []Op{op})
		if err != nil {
			t.Fatal(err)
		}
		return string(out["a.alloy"])
	}
	// One attribute: the other block keeps its old names.
	got := apply(Op{Op: "updateStdlib", Node: id("local.file_match.logs"), Name: "path_targets"})
	mustContain(t, got, `string.split(sys.env("LOG_DIRS"), ",")[0]`, `string.to_lower(sys.env("JOB"))`, `string.to_lower(trim_space(env("ENV")))`)
	// A block, with its nested blocks.
	got = apply(Op{Op: "updateStdlib", Node: id("loki.process.p")})
	mustContain(t, got, `split(sys.env("LOG_DIRS")`, `string.to_lower(string.trim_space(sys.env("ENV")))`)
	mustNotContain(t, got, `string.split`)
	// A whole file.
	got = apply(Op{Op: "updateStdlib", File: "a.alloy"})
	mustNotContain(t, got, ` split(`, `(env(`, `(trim_space(`, ` to_lower(`)
	// Nothing to update: refused, so the undo history gets no empty step.
	for _, op := range []Op{
		{Op: "updateStdlib", File: "a.alloy"},
		{Op: "updateStdlib", Node: id("loki.process.p"), Path: []BlockRef{{Name: "stage.static_labels"}}, Name: "values"},
	} {
		if _, err := Apply(map[string][]byte{"a.alloy": []byte(got)}, []Op{op}); err == nil {
			t.Errorf("%+v: no error", op)
		}
	}
}

func TestAlloyValidateOutput(t *testing.T) {
	sources := map[string]*source{"m.alloy": newSource("m.alloy", []byte("a\nb {\n}\n"))}
	warnOnly := "Warning: m.alloy:2:1: this stdlib function is deprecated; please refer to the documentation\n\n1 | a\n\nError: validation failed\n"
	other := "Warning: m.alloy:1:1: something else to know\n\nError: validation failed\n"
	both := warnOnly + "Error: m.alloy:2:1: cannot find the definition of component name \"b\"\n\nError: validation failed\n"
	if !onlyWarnings(warnOnly) || !onlyWarnings(other) || onlyWarnings(both) || onlyWarnings("Error: validation failed\n") {
		t.Error("onlyWarnings is wrong")
	}
	if ws := alloyWarnings(warnOnly, sources); len(ws) != 0 {
		t.Errorf("deprecation warnings are reported by the syntax step, got %+v", ws)
	}
	if ws := alloyWarnings(other, sources); len(ws) != 1 || ws[0].Severity != "warning" || ws[0].Range.Line != 1 {
		t.Errorf("got %+v", ws)
	}
	if es := alloyErrors(both, sources); len(es) != 1 || es[0].Range.Line != 2 {
		t.Errorf("got %+v", es)
	}
}

// With Alloy installed: a config that only uses old names passes Check, with
// the warnings listed; an error next to them still fails it.
func TestValidateDeprecated(t *testing.T) {
	needTool(t, "alloy")
	dir := t.TempDir()
	write := func(text string) {
		if err := os.WriteFile(filepath.Join(dir, "main.alloy"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	p, err := NewProject(dir)
	if err != nil {
		t.Fatal(err)
	}
	write(depSrc)
	v, err := p.Validate(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, pr := range v.Problems {
		if pr.Code == ProblemDeprecatedStdlib {
			n++
		} else if pr.Severity == "error" {
			t.Errorf("unexpected error: %+v", pr)
		}
	}
	if !v.OK || n != 5 {
		t.Errorf("ok=%v, %d deprecation warnings (want true, 5); steps %+v", v.OK, n, v.Steps)
	}
	write(depSrc + "\nloki.nonexistent \"y\" { }\n")
	v, err = p.Validate(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if v.OK {
		t.Errorf("an unknown component passed Check: %+v", v.Problems)
	}
}

func sprint(v any) string { return fmt.Sprint(v) }

// Every function in the table exists in Alloy with the arguments it lists:
// the example works, one argument too few or too many does not, and the
// list flag matches what it returns.
func TestStdlibTable(t *testing.T) {
	scope := vm.NewScope(nil)
	eval := func(src string) (any, error) {
		e, err := parser.ParseExpression(src)
		if err != nil {
			return nil, err
		}
		var v any
		return v, vm.New(e).Evaluate(scope, &v)
	}
	for _, f := range Stdlib {
		v, err := eval(f.Name + f.Example)
		if err != nil {
			t.Errorf("%s%s: %v", f.Name, f.Example, err)
			continue
		}
		// Base64 decoding gives bytes, which Alloy turns into text where text is expected.
		bytes := strings.Contains(f.Name, "base64") && !strings.Contains(f.Name, "to_")
		if _, isList := v.([]any); isList != f.List && !bytes {
			t.Errorf("%s returns %T; table says list=%v", f.Name, v, f.List)
		}
		args := splitArgs(f.Example)
		if len(args) != len(f.Params) && f.maxArgs() >= 0 {
			t.Errorf("%s: example has %d arguments, table lists %d", f.Name, len(args), len(f.Params))
		}
		if f.minArgs() > 0 {
			if _, err := eval(f.Name + "(" + strings.Join(args[:f.minArgs()-1], ", ") + ")"); err == nil {
				t.Errorf("%s accepts %d arguments; table says at least %d", f.Name, f.minArgs()-1, f.minArgs())
			}
		}
		if f.maxArgs() >= 0 {
			if _, err := eval(f.Name + "(" + strings.Join(append(args, `"extra"`), ", ") + ")"); err == nil {
				t.Errorf("%s accepts %d arguments; table says at most %d", f.Name, f.maxArgs()+1, f.maxArgs())
			}
		}
	}
}

// splitArgs splits "(a, [b, c], {d = 1})" into its top-level arguments.
func splitArgs(call string) []string {
	inner := strings.TrimSuffix(strings.TrimPrefix(call, "("), ")")
	var out []string
	depth, inStr, start := 0, false, 0
	for i := 0; i < len(inner); i++ {
		switch c := inner[i]; {
		case inStr && c == '\\':
			i++
		case c == '"':
			inStr = !inStr
		case inStr:
		case c == '(' || c == '[' || c == '{':
			depth++
		case c == ')' || c == ']' || c == '}':
			depth--
		case c == ',' && depth == 0:
			out = append(out, strings.TrimSpace(inner[start:i]))
			start = i + 1
		}
	}
	if s := strings.TrimSpace(inner[start:]); s != "" {
		out = append(out, s)
	}
	return out
}
