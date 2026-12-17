package core

import (
	"strings"
	"testing"

	"github.com/grafana/alloy/syntax/ast"
	"github.com/grafana/alloy/syntax/parser"
)

func hintsOf(t *testing.T, src string) []Problem {
	t.Helper()
	m := Analyze(map[string][]byte{"a.alloy": []byte(src)}, []string{"a.alloy"}, "a.alloy")
	var out []Problem
	for _, p := range m.Problems {
		if p.Code == ProblemQuotedCall || p.Code == ProblemArgCount || p.Code == ProblemListInList {
			out = append(out, p)
		}
	}
	return out
}

// The case that started this: a call typed into a list row became text.
func TestHintQuotedCallInList(t *testing.T) {
	src := "loki.source.kafka \"k\" {\n\tbrokers    = [\"string.split(sys.env(\\\"BROKERS\\\"))\"]\n\ttopics     = [\"t\"]\n\tforward_to = []\n}\n"
	ps := hintsOf(t, src)
	if len(ps) != 1 || ps[0].Code != ProblemQuotedCall || ps[0].Severity != "warning" {
		t.Fatalf("got %+v", ps)
	}
	f := ps[0].Fix
	if f == nil || f.Name != "brokers" || len(f.Path) != 0 || f.Value != `string.split(sys.env("BROKERS"))` {
		t.Fatalf("fix %+v", f)
	}
	mustContain(t, ps[0].Message, "not a function call", "becomes the whole value, without [ ]")
	if got := src[ps[0].Range.From:ps[0].Range.To]; !strings.HasPrefix(got, `"string.split`) {
		t.Errorf("range covers %q", got)
	}
	// Applying the fix leaves one problem: the missing separator.
	fixed, err := Apply(map[string][]byte{"a.alloy": []byte(src)}, []Op{{Op: "setAttr", Node: id("loki.source.kafka.k"), Name: f.Name, Value: f.Value}})
	if err != nil {
		t.Fatal(err)
	}
	ps = hintsOf(t, string(fixed["a.alloy"]))
	if len(ps) != 1 || ps[0].Code != ProblemArgCount || ps[0].Severity != "error" {
		t.Fatalf("after the fix: %+v", ps)
	}
	mustContain(t, ps[0].Message, "string.split needs 2 arguments (text, separator), but has 1")
}

func TestHints(t *testing.T) {
	wrap := func(attrs string) string {
		return "loki.process \"p\" {\n\tforward_to = []\n\n\tstage.static_labels {\n" + attrs + "\n\t}\n}\n"
	}
	cases := []struct {
		attrs string
		want  string // code:fix value, or "" for no hint
	}{
		// Quoted calls among other items: only that item loses its quotes.
		{`values = {a = "x", b = "sys.env(\"B\")"}`, `quoted-call:{a = "x", b = sys.env("B")}`},
		{"values = {a = `to_lower(\"X\")`}", `quoted-call:{a = to_lower("X")}`},
		// Text that only looks a bit like code is left alone.
		{`values = {a = "split here", b = "hello (world)", c = "foo(1)", d = "sys.env"}`, ``},
		// Argument counts, for old names too; any number where the function takes any number.
		{`values = {a = string.join(["a"])}`, `arg-count:`},
		{`values = {a = to_upper("a", "b")}`, `arg-count:`},
		{`values = {a = coalesce(), b = string.format("x"), c = string.trim_space(" a ")}`, ``},
		// A list in a list.
		{`values = [string.split("a,b", ",")]`, `list-in-list:string.split("a,b", ",")`},
		{`values = [string.split("a,b", ","), "c"]`, ``},
		{`values = [string.to_upper("a")]`, ``},
	}
	for _, c := range cases {
		ps := hintsOf(t, wrap("\t\t"+c.attrs))
		var got []string
		for _, p := range ps {
			s := p.Code + ":"
			if p.Fix != nil {
				s += p.Fix.Value
				if p.Fix.Name != "values" || len(p.Fix.Path) != 1 || p.Fix.Path[0] != (BlockRef{Name: "stage.static_labels"}) {
					t.Errorf("%s: fix points at %+v %s", c.attrs, p.Fix.Path, p.Fix.Name)
				}
			}
			got = append(got, s)
		}
		if strings.Join(got, " | ") != c.want {
			t.Errorf("%s\n got  %q\n want %q", c.attrs, strings.Join(got, " | "), c.want)
		}
	}
}

// A fix's text edit (code panel) gives the same file as its op (inspector).
func TestFixEditsMatchOps(t *testing.T) {
	srcs := []string{
		depSrc,
		"loki.source.kafka \"k\" {\n\tbrokers    = [\"string.split(sys.env(\\\"BROKERS\\\"))\"]\n\ttopics     = [\"t\", \"sys.env(\\\"T\\\")\"]\n\tforward_to = []\n}\n",
		"loki.process \"p\" {\n\tforward_to = []\n\n\tstage.static_labels {\n\t\tvalues = [string.split(\"a,b\", \",\")]\n\t}\n}\n",
		// A missing forward_to: empty block, and a block with something in it.
		"loki.relabel \"r\" { }\n\nloki.process \"p\" {\n\tstage.static_labels {\n\t\tvalues = {a = \"b\"}\n\t}\n}\n",
	}
	n := 0
	for _, src := range srcs {
		m := Analyze(map[string][]byte{"a.alloy": []byte(src)}, []string{"a.alloy"}, "a.alloy")
		for _, p := range m.Problems {
			if p.Fix == nil {
				continue
			}
			n++
			e := p.Fix.Edit
			if e == nil {
				t.Errorf("%s: fix without a text edit", p.Message)
				continue
			}
			// ASCII sources: UTF-16 offsets are byte offsets.
			byEdit, err := Format("a.alloy", []byte(src[:e.From]+e.Text+src[e.To:]))
			if err != nil {
				t.Errorf("%s: the edit gives invalid Alloy: %v", p.Message, err)
				continue
			}
			var op Op
			if p.Fix.Old != "" {
				// The inspector renames a whole attribute at once: compare one rename by
				// checking that the edit's result is what renaming that one call gives.
				calls := deprecatedCalls(mustParse(t, src))
				for _, c := range calls {
					if s := newSource("a.alloy", []byte(src)).rng(c.From, c.To); s.From == e.From {
						out, _ := renameCalls([]byte(src), []stdlibCall{c}, 0, len(src))
						want, _ := Format("a.alloy", out)
						if string(byEdit) != string(want) {
							t.Errorf("%s: edit gives\n%s\nwant\n%s", p.Message, byEdit, want)
						}
					}
				}
				continue
			}
			op = Op{Op: "setAttr", Node: p.Node, Path: p.Fix.Path, Name: p.Fix.Name, Value: p.Fix.Value}
			byOp, err := Apply(map[string][]byte{"a.alloy": []byte(src)}, []Op{op})
			if err != nil {
				t.Errorf("%s: %v", p.Message, err)
				continue
			}
			if string(byEdit) != string(byOp["a.alloy"]) {
				t.Errorf("%s: edit gives\n%s\nop gives\n%s", p.Message, byEdit, byOp["a.alloy"])
			}
		}
	}
	if n < 10 {
		t.Errorf("only %d fixes checked", n)
	}
}

func mustParse(t *testing.T, src string) *ast.File {
	t.Helper()
	f, err := parser.ParseFile("a.alloy", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	return f
}
