package core

import (
	"strings"
	"testing"
)

const importMod = `declare "parse" {
	argument "forward_to" { }
	loki.process "p" {
		forward_to = argument.forward_to.value
	}
	export "receiver" {
		value = loki.process.p.receiver
	}
}
`

func TestImports(t *testing.T) {
	files := map[string][]byte{
		"modules/parse.alloy": []byte(importMod),
		"lib/one.alloy":       []byte(strings.ReplaceAll(importMod, `"parse"`, `"one"`)),
		"main.alloy": []byte(`import.file "mods" {
	filename = coalesce(sys.env("MODS"), "/nowhere")
}

import.file "lib" {
	filename = file.path_join(module_path, "lib", "one.alloy")
}

import.git "remote" {
	repository = "https://example.com/x.git"
	path       = "elsewhere"
}

mods.parse "a" {
	forward_to = [loki.write.out.receiver]
}

loki.source.file "f" {
	targets    = []
	forward_to = [mods.parse.a.receiver, lib.one.b.receiver]
}

lib.one "b" {
	forward_to = []
}

mods.missing "c" { }

remote.thing "d" { }

loki.write "out" {
	endpoint {
		url = "http://loki"
	}
}
`),
	}
	m := AnalyzeWith(files, []string{"main.alloy"}, "main.alloy", Options{Root: "/srv/proj", Env: map[string]string{"MODS": "/srv/proj/modules"}})
	imports := map[string]Import{}
	for _, i := range m.Imports {
		imports[i.Label] = i
	}
	if got := imports["mods"]; got.Target != "modules" || len(got.Declares) != 1 || got.Declares[0].Name != "parse" {
		t.Errorf("mods: %+v", got)
	}
	if got := imports["lib"]; got.Target != "lib/one.alloy" || len(got.Declares) != 1 {
		t.Errorf("lib: %+v", got)
	}
	if got := imports["remote"]; got.Target != "" || !strings.Contains(got.Note, "not found") {
		t.Errorf("remote: %+v", got)
	}
	node := func(id string) *Node {
		for i := range m.Nodes {
			if m.Nodes[i].ID == id {
				return &m.Nodes[i]
			}
		}
		t.Fatalf("no node %s", id)
		return nil
	}
	a := node("file:main.alloy/mods.parse.a")
	if a.Origin != OriginImported || a.Defined != "modules/parse.alloy" || strings.Join(a.Arguments, ",") != "forward_to" || strings.Join(a.Exports, ",") != "receiver" {
		t.Errorf("mods.parse: %+v", a)
	}
	if b := node("file:main.alloy/lib.one.b"); b.Defined != "lib/one.alloy" {
		t.Errorf("lib.one: %+v", b)
	}
	if imp := node("file:main.alloy/import.file.mods"); imp.Target != "modules" {
		t.Errorf("import node: %+v", imp)
	}
	// The export's type is traced through the module: loki.source.file pushes into it.
	for _, e := range m.Edges {
		if e.Holder == "file:main.alloy/loki.source.file.f" && e.Exporter == a.ID && !e.Push {
			t.Errorf("edge into an imported receiver should push: %+v", e)
		}
	}
	var warned bool
	for _, p := range m.Problems {
		if p.Node == "file:main.alloy/mods.missing.c" && strings.Contains(p.Message, `has no declare "missing"`) {
			warned = true
		}
		if p.Node == "file:main.alloy/remote.thing.d" {
			t.Errorf("unresolved imports give no warning: %s", p.Message)
		}
	}
	if !warned {
		t.Errorf("no warning for a missing declare: %+v", m.Problems)
	}

	// Without the variable the import stays unresolved, with a hint.
	m = AnalyzeWith(files, []string{"main.alloy"}, "main.alloy", Options{Root: "/srv/proj"})
	for _, i := range m.Imports {
		if i.Label == "mods" && (i.Target != "" || !strings.Contains(i.Note, "/nowhere")) {
			t.Errorf("mods without env: %+v", i)
		}
	}
}
