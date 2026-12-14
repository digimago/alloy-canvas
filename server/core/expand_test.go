package core

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestExpand(t *testing.T) {
	dir := t.TempDir()
	p, _ := NewProject(dir)
	os.MkdirAll(filepath.Join(dir, "modules"), 0o755)
	write(t, dir, "modules/pipe.alloy", `declare "pipe" {
  argument "forward_to" { }
  export "receiver" {
    value = loki.process.parse.receiver
  }
  loki.process "parse" {
    forward_to = [loki.relabel.inner.receiver]
  }
  loki.relabel "inner" {
    forward_to = argument.forward_to.value
    rule { }
  }
}
`)
	write(t, dir, "modules/outer.alloy", `declare "outer" {
  argument "forward_to" { }
  export "receiver" {
    value = pipe.nested.receiver
  }
  pipe "nested" {
    forward_to = argument.forward_to.value
  }
}
`)
	write(t, dir, "main.alloy", `import.file "mods" {
  filename = "modules"
}

loki.source.file "logs" {
  targets    = []
  forward_to = [mods.outer.default.receiver]
}

mods.outer "default" {
  forward_to = [loki.write.out.receiver]
}

loki.write "out" {
  endpoint {
    url = "http://loki"
  }
}
`)
	m, err := p.Expand("main.alloy")
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]Node{}
	for _, n := range m.Nodes {
		ids[n.ID] = n
	}
	outer := "file:main.alloy/mods.outer.default"
	nested := outer + ExpandSep + "declare:modules/outer/pipe.nested"
	parse := nested + ExpandSep + "declare:modules/pipe/loki.process.parse"
	inner := nested + ExpandSep + "declare:modules/pipe/loki.relabel.inner"
	for id, parent := range map[string]string{outer: "", nested: outer, parse: nested, inner: nested} {
		if n, ok := ids[id]; !ok || n.Parent != parent {
			t.Errorf("node %s: %+v (want parent %q)", id, n, parent)
		}
	}
	if ids[outer].Kind != KindDeclare || ids[nested].Kind != KindDeclare {
		t.Error("instances are not boxes")
	}
	var flow [][2]string
	for _, e := range m.Edges {
		flow = append(flow, [2]string{e.Source, e.Target})
	}
	for _, want := range [][2]string{
		{"file:main.alloy/loki.source.file.logs", parse},
		{parse, inner},
		{inner, "file:main.alloy/loki.write.out"},
	} {
		if !slices.Contains(flow, want) {
			t.Errorf("missing edge %s -> %s in %v", want[0], want[1], flow)
		}
	}
	if len(m.Edges) != 3 {
		t.Errorf("edges: %v", flow)
	}
	if len(m.Files) != 3 || !m.ReadOnly {
		t.Errorf("files %d, readOnly %v", len(m.Files), m.ReadOnly)
	}
}
