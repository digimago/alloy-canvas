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
