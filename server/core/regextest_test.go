package core

import (
	"strings"
	"testing"
)

func TestRegexFirst(t *testing.T) {
	res := TestRegex(RegexTest{
		Pattern: `src=(?P<src_ip>\S+) dst=(?P<dst_ip>\S+)(?: user=(?P<user>\S+))?`,
		Mode:    RegexFirst,
		Lines:   []string{"act=deny src=10.0.0.1 dst=10.0.0.2 src=1.1.1.1 dst=2.2.2.2", "no match here", "é src=ü dst=x"},
	})
	if res.Error != "" {
		t.Fatal(res.Error)
	}
	if strings.Join(res.Groups, ",") != "src_ip,dst_ip,user" {
		t.Fatalf("groups %v", res.Groups)
	}
	l0 := res.Lines[0]
	if len(l0.Matches) != 1 || l0.Matches[0].Groups[0].Value != "10.0.0.1" || l0.Matches[0].Span.From != 9 {
		t.Fatalf("first line: %+v", l0)
	}
	if g := l0.Matches[0].Groups[2]; g.Span != nil || g.Value != "" {
		t.Fatalf("optional group that did not take part: %+v", g)
	}
	if len(res.Lines[1].Matches) != 0 {
		t.Fatal("second line should not match")
	}
	// Offsets count UTF-16 units, as JavaScript does: "é " is 2 units (3 bytes).
	if g := res.Lines[2].Matches[0].Groups[0]; g.Value != "ü" || g.Span.From != 6 || g.Span.To != 7 {
		t.Fatalf("utf16 span: %+v", g)
	}
}

func TestRegexAll(t *testing.T) {
	res := TestRegex(RegexTest{Pattern: `password=(\S+)`, Mode: RegexAll, Lines: []string{"password=a x password=b"}})
	if n := len(res.Lines[0].Matches); n != 2 {
		t.Fatalf("want 2 matches, got %d", n)
	}
	if res.Groups[0] != "" {
		t.Fatalf("unnamed group: %q", res.Groups[0])
	}
}

func TestRegexRelabel(t *testing.T) {
	repl := "${1}:$2"
	res := TestRegex(RegexTest{Pattern: `(.+);(\d+)`, Mode: RegexRelabel, Replacement: &repl, Lines: []string{"web;8080", "x web;8080 y;z"}})
	if r := res.Lines[0].Replaced; r == nil || *r != "web:8080" {
		t.Fatalf("replaced: %v", r)
	}
	// Relabel expressions must match the whole value.
	if len(res.Lines[1].Matches) != 0 || res.Lines[1].Replaced != nil {
		t.Fatalf("anchored: %+v", res.Lines[1])
	}
	def := TestRegex(RegexTest{Pattern: `(.*)-prod`, Mode: RegexRelabel, Lines: []string{"api-prod"}})
	if r := def.Lines[0].Replaced; r == nil || *r != "api" {
		t.Fatalf("default replacement $1: %v", r)
	}
}

func TestRegexError(t *testing.T) {
	res := TestRegex(RegexTest{Pattern: `(?<name>x`, Mode: RegexFirst, Lines: []string{"x"}})
	if !strings.Contains(res.Error, "missing closing )") {
		t.Fatalf("error: %q", res.Error)
	}
	many := make([]string, MaxRegexLines+5)
	if r := TestRegex(RegexTest{Pattern: "x", Lines: many}); !r.Clipped || len(r.Lines) != MaxRegexLines {
		t.Fatalf("clip: %v %d", r.Clipped, len(r.Lines))
	}
}

// A broken expression is explained in plain words, with the spot to look at.
func TestRegexProblems(t *testing.T) {
	cases := []struct {
		pattern, what string
		span          *Span
	}{
		{`^(?P<ip>\S+ (\d+`, "2 ( groups are never closed; the last one is marked.", &Span{From: 12, To: 13}},
		{`^(a|b) (c`, "A ( group is never closed.", &Span{From: 7, To: 8}},
		{`[(]x(y`, "A ( group is never closed.", &Span{From: 4, To: 5}},
		{`\(a)b`, "This ) has no ( to close.", &Span{From: 3, To: 4}},
		{`[a-z`, "A [ character class is never closed with ].", &Span{From: 0, To: 4}},
		{`foo(?=bar)`, "This (? syntax is not supported.", &Span{From: 3, To: 6}},
		{`*abc`, "A *, +, ? or {n} has nothing in front of it to repeat.", &Span{From: 0, To: 1}},
		{`a\qb`, "This escape does not exist in Go's regular expressions.", &Span{From: 1, To: 3}},
		{`é(?P<a-b>a)`, "This group name is not valid.", &Span{From: 1, To: 9}},
	}
	for _, c := range cases {
		r := TestRegex(RegexTest{Pattern: c.pattern, Mode: RegexFirst})
		if r.Problem == nil || r.Problem.What != c.what || r.Problem.Hint == "" {
			t.Errorf("%s: problem %+v, want %q with a hint", c.pattern, r.Problem, c.what)
			continue
		}
		if c.span != nil && (r.Problem.Span == nil || *r.Problem.Span != *c.span) {
			t.Errorf("%s: span %+v, want %+v", c.pattern, r.Problem.Span, c.span)
		}
	}
	// Relabel wraps the pattern in ^(?:…)$; the span still points into the pattern.
	if r := TestRegex(RegexTest{Pattern: `[a`, Mode: RegexRelabel}); r.Problem == nil || r.Problem.Span != nil && r.Problem.Span.From != 0 {
		t.Errorf("relabel: %+v", r.Problem)
	}
}

func TestRegexWarnings(t *testing.T) {
	for pattern, want := range map[string]string{
		"`^foo$`":     "leave them out",
		`"level=\w+"`: "leave them out",
		`\\d+ items`:  "one backslash",
		`^\d+ items`:  "",
	} {
		w := TestRegex(RegexTest{Pattern: pattern, Mode: RegexFirst}).Warnings
		got := strings.Join(w, " ")
		if want == "" && got != "" || want != "" && !strings.Contains(got, want) {
			t.Errorf("%s: warnings %q, want %q", pattern, got, want)
		}
	}
}
