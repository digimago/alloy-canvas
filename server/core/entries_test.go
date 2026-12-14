package core

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// Plain maps and lists come with their entries, so the inspector can edit
// them as rows; anything else is edited as one expression.
func TestAttrEntries(t *testing.T) {
	p := configProject(t, "{}")
	src := `loki.process "p" {
	forward_to = []

	stage.json {
		expressions = {trace_id = "", "app.name" = "kubernetes.app", level = sys.env("LVL")}
	}

	stage.labels {
		values = {}
	}

	stage.label_drop {
		values = ["filename", "host"]
	}

	stage.static_labels {
		values = {
			// kept for the dashboards
			env = "prod",
		}
	}

	stage.template {
		source   = "x"
		template = "{{ .Value }}"
	}
}

discovery.relabel "r" {
	targets = discovery.docker.d.targets
}
`
	if err := os.WriteFile(filepath.Join(p.Root, "main.alloy"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := p.Open("main.alloy")
	if err != nil {
		t.Fatal(err)
	}
	attr := func(node string, block int, name string) Attr {
		t.Helper()
		for _, n := range m.Nodes {
			if n.Component+"."+n.Label != node {
				continue
			}
			attrs := n.Attrs
			if block >= 0 {
				attrs = n.Blocks[block].Attrs
			}
			for _, a := range attrs {
				if a.Name == name {
					return a
				}
			}
		}
		t.Fatalf("no attribute %s of %s", name, node)
		return Attr{}
	}
	cases := []struct {
		name    string
		a       Attr
		shape   string
		entries []Entry
	}{
		{"map with quoted key and expression", attr("loki.process.p", 0, "expressions"), "map", []Entry{
			{Key: "trace_id", Text: `""`}, {Key: "app.name", Text: `"kubernetes.app"`}, {Key: "level", Text: `sys.env("LVL")`},
		}},
		{"empty map", attr("loki.process.p", 1, "values"), "map", nil},
		{"list", attr("loki.process.p", 2, "values"), "list", []Entry{{Text: `"filename"`}, {Text: `"host"`}}},
		{"map with a comment", attr("loki.process.p", 3, "values"), "", nil},
		{"empty list", attr("loki.process.p", -1, "forward_to"), "list", nil},
		{"string", attr("loki.process.p", 4, "template"), "", nil},
		{"reference", attr("discovery.relabel.r", -1, "targets"), "", nil},
	}
	for _, c := range cases {
		if c.a.Shape != c.shape || !reflect.DeepEqual(c.a.Entries, c.entries) {
			t.Errorf("%s: shape %q entries %+v, want %q %+v", c.name, c.a.Shape, c.a.Entries, c.shape, c.entries)
		}
	}
}
