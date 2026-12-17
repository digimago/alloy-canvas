package core

import (
	"strings"
	"testing"
)

func noOutputProblems(t *testing.T, files map[string]string, show ...string) []string {
	t.Helper()
	in := map[string][]byte{}
	for k, v := range files {
		in[k] = []byte(v)
	}
	m := Analyze(in, show, show[0])
	var got []string
	for _, p := range m.Problems {
		if p.Code == ProblemNoOutput {
			got = append(got, p.Message)
		}
	}
	return got
}

func TestNoOutputs(t *testing.T) {
	cases := []struct {
		name, src string
		want      string // part of the one warning, or "" for none
	}{
		{"unused", `loki.relabel "r" {
	forward_to = []
}
`, "forward_to is empty and nothing uses loki.relabel.r, so it has no outputs. Add where to send to, or use its rules elsewhere (relabel_rules = loki.relabel.r.rules)."},
		{"rules used", `loki.relabel "r" {
	forward_to = []
}

loki.source.kafka "k" {
	brokers       = ["b"]
	topics        = ["t"]
	forward_to    = [loki.echo.e.receiver]
	relabel_rules = loki.relabel.r.rules
}

loki.echo "e" { }
`, ""},
		{"receiver used", `loki.relabel "r" {
	forward_to = []
}

loki.source.kafka "k" {
	brokers    = ["b"]
	topics     = ["t"]
	forward_to = [loki.relabel.r.receiver]
}
`, "forward_to is empty: what is sent to loki.relabel.r.receiver is dropped here."},
		{"no rules export", `loki.process "p" {
	forward_to = []
}
`, "nothing uses loki.process.p, so it has no outputs. Add where to send to."},
		{"source", `local.file_match "f" {
	path_targets = [{"__path__" = "/var/log/*.log"}]
}

loki.source.file "s" {
	targets    = local.file_match.f.targets
	forward_to = []
}
`, "forward_to is empty: what loki.source.file.s reads goes nowhere. Add where to send it."},
		{"forwards somewhere", `loki.relabel "r" {
	forward_to = [loki.echo.e.receiver]
}

loki.echo "e" { }
`, ""},
		{"computed", `loki.relabel "r" {
	forward_to = sys.env("X") == "" ? [] : []
}
`, ""},
		// A module's way out is its export block, in the same scope.
		{"exported from a module", `declare "m" {
	loki.relabel "r" {
		forward_to = []
	}

	export "rules" {
		value = loki.relabel.r.rules
	}
}
`, ""},
		{"unused in a module", `declare "m" {
	loki.relabel "r" {
		forward_to = []
	}
}
`, "nothing uses loki.relabel.r"},
	}
	for _, c := range cases {
		got := noOutputProblems(t, map[string]string{"a.alloy": c.src}, "a.alloy")
		switch {
		case c.want == "" && len(got) > 0:
			t.Errorf("%s: want no warning, got %q", c.name, got)
		case c.want != "" && (len(got) != 1 || !strings.Contains(got[0], c.want)):
			t.Errorf("%s: want %q, got %q", c.name, c.want, got)
		}
	}
}

// A new component starts with forward_to = [] (valid), and a connection fills it.
func TestAddBlockWritesEmptyForwardTo(t *testing.T) {
	out, err := Apply(map[string][]byte{"a.alloy": []byte("loki.echo \"e\" { }\n")}, []Op{
		{Op: "addBlock", File: "a.alloy", Component: "loki.relabel"},
		{Op: "addBlock", File: "a.alloy", Component: "loki.echo", Label: "e2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := string(out["a.alloy"]); !strings.Contains(got, "loki.relabel \"default\" {\n\tforward_to = []\n}") || !strings.Contains(got, "loki.echo \"e2\" { }") {
		t.Errorf("got\n%s", got)
	}
	out, err = Apply(out, []Op{{Op: "connect", Node: "file:a.alloy/loki.relabel.default", Name: "forward_to", Ref: "loki.echo.e.receiver"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := string(out["a.alloy"]); !strings.Contains(got, "forward_to = [loki.echo.e.receiver]") {
		t.Errorf("connect into []: got\n%s", got)
	}
}

// A component without its required forward_to: an error, with a fix that adds forward_to = [].
func TestMissingForwardToFix(t *testing.T) {
	src := "loki.relabel \"r\" { }\n"
	m := Analyze(map[string][]byte{"a.alloy": []byte(src)}, []string{"a.alloy"}, "a.alloy")
	var fix *Fix
	for _, p := range m.Problems {
		if p.Message == `missing required attribute "forward_to"` {
			fix = p.Fix
		}
	}
	if fix == nil || fix.Label != "Add forward_to = []" {
		t.Fatalf("fix = %+v", fix)
	}
	out, err := Apply(map[string][]byte{"a.alloy": []byte(src)}, []Op{{Op: "setAttr", Node: "file:a.alloy/loki.relabel.r", Path: fix.Path, Name: fix.Name, Value: fix.Value}})
	if err != nil {
		t.Fatal(err)
	}
	if got := string(out["a.alloy"]); got != "loki.relabel \"r\" {\n\tforward_to = []\n}\n" {
		t.Errorf("got %q", got)
	}
}
