package core

import (
	"strings"
	"testing"
)

const base = `// Header comment.

local.file_match "app" {
	path_targets = [{"__path__" = "/var/log/*.log"}] // trailing
}

// Comment owned by the source.
loki.source.file "app" {
	targets    = local.file_match.app.targets
	forward_to = [
		loki.process.parse.receiver, // first receiver
		loki.write.default.receiver,
	]
}

loki.process "parse" {
	forward_to = [loki.write.default.receiver]

	// Parse the level.
	stage.regex {
		expression = "(?P<level>\\w+)"
	}

	stage.labels {
		values = {level = ""}
	}
}

loki.write "default" {
	endpoint {
		url = "http://loki/loki/api/v1/push"
	}
}
`

func id(local string) string { return "file:a.alloy/" + local }

func run(t *testing.T, src string, ops ...Op) string {
	t.Helper()
	files := map[string][]byte{"a.alloy": []byte(src)}
	changed, err := Apply(files, ops)
	if err != nil {
		t.Fatal(err)
	}
	if out, ok := changed["a.alloy"]; ok {
		return string(out)
	}
	return src
}

// mustContain checks fragments appear, in order.
func mustContain(t *testing.T, got string, parts ...string) {
	t.Helper()
	rest := got
	for _, p := range parts {
		i := strings.Index(rest, p)
		if i < 0 {
			t.Fatalf("missing (or out of order) %q in:\n%s", p, got)
		}
		rest = rest[i+len(p):]
	}
}

func mustNotContain(t *testing.T, got string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if strings.Contains(got, p) {
			t.Fatalf("unexpected %q in:\n%s", p, got)
		}
	}
}

// Comments of unrelated blocks must always survive.
func keepsComments(t *testing.T, got string) {
	t.Helper()
	mustContain(t, got, "// Header comment.")
	mustContain(t, got, "// trailing")
}

func TestAddBlock(t *testing.T) {
	got := run(t, base, Op{Op: "addBlock", File: "a.alloy", Component: "loki.relabel"})
	mustContain(t, got, "loki.write \"default\"", "loki.relabel \"default\" {\n\tforward_to = []\n}")
	keepsComments(t, got)
	// A second one gets a free label.
	got = run(t, got, Op{Op: "addBlock", File: "a.alloy", Component: "loki.relabel"})
	mustContain(t, got, "loki.relabel \"default_2\"")
	// Explicit label taken.
	_, err := Apply(map[string][]byte{"a.alloy": []byte(got)}, []Op{{Op: "addBlock", File: "a.alloy", Component: "loki.relabel", Label: "default"}})
	if err == nil {
		t.Fatal("expected an error for a taken label")
	}
}

func TestAddBlockInDeclare(t *testing.T) {
	src := "declare \"m\" {\n\targument \"forward_to\" { }\n\n\t// last\n\tloki.process \"p\" {\n\t\tforward_to = argument.forward_to.value\n\t}\n}\n"
	files := map[string][]byte{"mod/m.alloy": []byte(src)}
	changed, err := Apply(files, []Op{{Op: "addBlock", Scope: "declare:mod/m", Component: "loki.relabel", Label: "r"}})
	if err != nil {
		t.Fatal(err)
	}
	got := string(changed["mod/m.alloy"])
	mustContain(t, got, "// last", "loki.process \"p\"", "\tloki.relabel \"r\" {\n\t\tforward_to = []\n\t}\n}")
}

func TestRemoveBlock(t *testing.T) {
	got := run(t, base, Op{Op: "removeBlock", Node: id("loki.source.file.app")})
	mustNotContain(t, got, "loki.source.file", "Comment owned by the source", "first receiver")
	keepsComments(t, got)
	mustContain(t, got, "// Parse the level.")
}

func TestRemoveBlockWithRefs(t *testing.T) {
	got := run(t, base, Op{Op: "removeBlock", Node: id("loki.write.default"), RemoveRefs: true})
	mustNotContain(t, got, "loki.write")
	// The list in loki.source.file keeps its other element and comment.
	mustContain(t, got, "loki.process.parse.receiver, // first receiver")
	// loki.process had only this receiver: an empty list remains.
	mustContain(t, got, "forward_to = []")
	keepsComments(t, got)

	// Without removeRefs the references stay (and become problems).
	got = run(t, base, Op{Op: "removeBlock", Node: id("loki.write.default")})
	mustContain(t, got, "loki.write.default.receiver")
}

func TestRenameBlock(t *testing.T) {
	got := run(t, base, Op{Op: "renameBlock", Node: id("loki.write.default"), Label: "cloud"})
	mustContain(t, got, "loki.write \"cloud\"")
	mustNotContain(t, got, "loki.write.default")
	if strings.Count(got, "loki.write.cloud.receiver") != 2 {
		t.Fatalf("references not all renamed:\n%s", got)
	}
	keepsComments(t, got)
	mustContain(t, got, "// first receiver")

	_, err := Apply(map[string][]byte{"a.alloy": []byte(base)}, []Op{{Op: "renameBlock", Node: id("loki.write.default"), Label: "bad-label"}})
	if err == nil {
		t.Fatal("expected an error for an invalid label")
	}
}

func TestSetAndUnsetAttr(t *testing.T) {
	// Replace a value: trailing comment stays on the line.
	got := run(t, base, Op{Op: "setAttr", Node: id("local.file_match.app"), Name: "path_targets", Value: `[{"__path__" = "/srv/*.log"}]`})
	mustContain(t, got, `path_targets = [{"__path__" = "/srv/*.log"}] // trailing`)

	// New attribute in a nested block.
	got = run(t, base, Op{Op: "setAttr", Node: id("loki.write.default"), Path: []BlockRef{{"endpoint", 0}}, Name: "batch_wait", Value: `"5s"`})
	mustContain(t, got, "endpoint {", `url        = "http://loki`, `batch_wait = "5s"`)

	// New attribute goes after the existing attributes, before nested blocks.
	got = run(t, base, Op{Op: "setAttr", Node: id("loki.process.parse"), Name: "stage_x", Value: "1"})
	mustContain(t, got, "forward_to = [loki.write.default.receiver]", "stage_x    = 1", "// Parse the level.")

	// Unset removes the line (and its trailing comment).
	got = run(t, base, Op{Op: "unsetAttr", Node: id("local.file_match.app"), Name: "path_targets"})
	mustNotContain(t, got, "path_targets", "// trailing")
	mustContain(t, got, "// Header comment.")

	// Invalid expressions are refused.
	_, err := Apply(map[string][]byte{"a.alloy": []byte(base)}, []Op{{Op: "setAttr", Node: id("loki.write.default"), Name: "x", Value: `"unterminated`}})
	if err == nil {
		t.Fatal("expected an error for an invalid expression")
	}
}

func TestConnectDisconnect(t *testing.T) {
	src := base + "\nloki.relabel \"r\" {\n\tforward_to = []\n}\n"
	// Append to a multi-line list with a trailing comma.
	got := run(t, src, Op{Op: "connect", Node: id("loki.source.file.app"), Name: "forward_to", Ref: "loki.relabel.r.receiver"})
	mustContain(t, got, "loki.process.parse.receiver, // first receiver", "loki.write.default.receiver,", "loki.relabel.r.receiver,")
	// Connecting twice is a no-op.
	again := run(t, got, Op{Op: "connect", Node: id("loki.source.file.app"), Name: "forward_to", Ref: "loki.relabel.r.receiver"})
	if again != got {
		t.Fatal("second connect changed the file")
	}
	// Into an empty list.
	got = run(t, src, Op{Op: "connect", Node: id("loki.relabel.r"), Name: "forward_to", Ref: "loki.write.default.receiver"})
	mustContain(t, got, "forward_to = [loki.write.default.receiver]")
	// Missing list attribute is created as a list (catalog: []loki.LogsReceiver).
	got = run(t, base, Op{Op: "unsetAttr", Node: id("loki.process.parse"), Name: "forward_to"},
		Op{Op: "connect", Node: id("loki.process.parse"), Name: "forward_to", Ref: "loki.write.default.receiver"})
	mustContain(t, got, "forward_to = [loki.write.default.receiver]")
	// targets takes []discovery.Target and the export is one: it is the value
	// (replaced, never wrapped in a list).
	got = run(t, base, Op{Op: "connect", Node: id("loki.source.file.app"), Name: "targets", Ref: "local.file_match.other.targets"})
	mustContain(t, got, "targets    = local.file_match.other.targets")
	got = run(t, base, Op{Op: "unsetAttr", Node: id("loki.source.file.app"), Name: "targets"},
		Op{Op: "connect", Node: id("loki.source.file.app"), Name: "targets", Ref: "local.file_match.app.targets"})
	mustContain(t, got, "\ttargets = local.file_match.app.targets\n")

	// Disconnect the first element: its inline comment goes with it.
	got = run(t, base, Op{Op: "disconnect", Node: id("loki.source.file.app"), Name: "forward_to", Index: 0})
	mustNotContain(t, got, "loki.process.parse.receiver", "first receiver")
	mustContain(t, got, "loki.write.default.receiver")
	// Disconnect the last element.
	got = run(t, base, Op{Op: "disconnect", Node: id("loki.source.file.app"), Name: "forward_to", Index: 1})
	mustContain(t, got, "loki.process.parse.receiver")
	mustNotContain(t, got, "loki.write.default.receiver,\n\t]")
	// Disconnect a single reference: attribute goes.
	got = run(t, base, Op{Op: "disconnect", Node: id("loki.source.file.app"), Name: "targets", Index: 0})
	mustNotContain(t, got, "\ttargets")
	keepsComments(t, got)
}

// Putting a component between two others is addBlock + connect + replaceRef
// in one batch; the list keeps its order and comments.
func TestInsertBetween(t *testing.T) {
	got := run(t, base,
		Op{Op: "addBlock", File: "a.alloy", Component: "loki.relabel", Label: "mid"},
		Op{Op: "connect", Node: id("loki.relabel.mid"), Name: "forward_to", Ref: "loki.write.default.receiver"},
		Op{Op: "replaceRef", Node: id("loki.source.file.app"), Name: "forward_to", Index: 1, Ref: "loki.relabel.mid.receiver"},
	)
	mustContain(t, got, "loki.process.parse.receiver, // first receiver\n\t\tloki.relabel.mid.receiver,\n\t]",
		"loki.relabel \"mid\" {\n\tforward_to = [loki.write.default.receiver]\n}")
	keepsComments(t, got)
	// A single reference is replaced as a whole.
	got = run(t, base, Op{Op: "replaceRef", Node: id("loki.source.file.app"), Name: "targets", Ref: "discovery.relabel.x.output"})
	mustContain(t, got, "targets    = discovery.relabel.x.output")
	// Out of range, unset, or not a plain reference: refused.
	for _, op := range []Op{
		{Op: "replaceRef", Node: id("loki.source.file.app"), Name: "forward_to", Index: 2, Ref: "a.b.c"},
		{Op: "replaceRef", Node: id("loki.write.default"), Name: "external_labels", Ref: "a.b.c"},
		{Op: "replaceRef", Node: id("local.file_match.app"), Name: "path_targets", Ref: "a.b.c"},
		{Op: "replaceRef", Node: id("loki.source.file.app"), Name: "targets", Ref: "a.b c"},
	} {
		if _, err := Apply(map[string][]byte{"a.alloy": []byte(base)}, []Op{op}); err == nil {
			t.Errorf("%+v: no error", op)
		}
	}
}

func TestNestedBlocks(t *testing.T) {
	node := id("loki.process.parse")
	// Append a stage at the end.
	got := run(t, base, Op{Op: "addNestedBlock", Node: node, Name: "stage.drop", Index: -1})
	mustContain(t, got, "stage.regex", "stage.labels", "stage.drop { }")
	// Insert at position 0.
	got = run(t, base, Op{Op: "addNestedBlock", Node: node, Name: "stage.json", Index: 0})
	mustContain(t, got, "stage.json { }", "// Parse the level.", "stage.regex")
	// Nested inside a nested block.
	got = run(t, base, Op{Op: "addNestedBlock", Node: id("loki.write.default"), Path: []BlockRef{{"endpoint", 0}}, Name: "basic_auth", Index: -1})
	mustContain(t, got, "endpoint {", "basic_auth { }")
	// Remove takes the block's leading comment.
	got = run(t, base, Op{Op: "removeNestedBlock", Node: node, Path: []BlockRef{{"stage.regex", 0}}})
	mustNotContain(t, got, "stage.regex", "Parse the level")
	mustContain(t, got, "stage.labels")
	// Move down, then back up: comments travel with the block.
	got = run(t, base, Op{Op: "moveNestedBlock", Node: node, Path: []BlockRef{{"stage.regex", 0}}, To: 1})
	mustContain(t, got, "stage.labels", "// Parse the level.", "stage.regex")
	back := run(t, got, Op{Op: "moveNestedBlock", Node: node, Path: []BlockRef{{"stage.regex", 0}}, To: 0})
	if back != base {
		t.Fatalf("move down and up is not a round trip:\n%s", back)
	}
}

func TestApplyIsAtomic(t *testing.T) {
	files := map[string][]byte{"a.alloy": []byte(base)}
	_, err := Apply(files, []Op{
		{Op: "addBlock", File: "a.alloy", Component: "loki.relabel"},
		{Op: "removeBlock", Node: id("nope.nope")},
	})
	if err == nil {
		t.Fatal("expected an error")
	}
	if string(files["a.alloy"]) != base {
		t.Fatal("input was modified")
	}
}

// Every op on the real corpus keeps all comments of other blocks.
func TestCorpusEditsKeepComments(t *testing.T) {
	p, _ := NewProject(corpus)
	m, err := p.Open("loki-demo/scene-5-end/modules")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for _, f := range m.Files {
		files[f.Path] = []byte(f.Text)
	}
	for _, n := range m.Nodes {
		if n.Kind != KindComponent {
			continue
		}
		changed, err := Apply(files, []Op{{Op: "removeBlock", Node: n.ID, RemoveRefs: true}})
		if err != nil {
			t.Fatalf("%s: %v", n.ID, err)
		}
		for path, out := range changed {
			before := files[path]
			// Every comment line outside the removed block must still be there.
			for _, line := range strings.Split(string(before), "\n") {
				l := strings.TrimSpace(line)
				if !strings.HasPrefix(l, "//") {
					continue
				}
				if strings.Contains(string(before[n.Range.From:n.Range.To]), l) || l == strings.TrimSpace(n.Comment) {
					continue
				}
				if !strings.Contains(string(out), l) {
					t.Errorf("removing %s lost comment %q", n.ID, l)
				}
			}
		}
	}
}
