package core

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite golden files")

const corpus = "../../testdata"

// TestGolden opens every corpus directory and compares the model (without
// file texts) with testdata/golden/<dir>.json.
func TestGolden(t *testing.T) {
	p, err := NewProject(corpus)
	if err != nil {
		t.Fatal(err)
	}
	files, err := p.Files()
	if err != nil {
		t.Fatal(err)
	}
	dirs := map[string]bool{}
	for _, f := range files {
		dirs[filepath.Dir(f)] = true
	}
	for dir := range dirs {
		if strings.HasPrefix(dir, "golden") {
			continue
		}
		t.Run(dir, func(t *testing.T) {
			m, err := p.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			for i := range m.Files {
				m.Files[i].Text = "" // the corpus itself is the input; keep goldens small
			}
			got, _ := json.MarshalIndent(m, "", "  ")
			got = append(got, '\n')
			golden := filepath.Join(corpus, "golden", strings.ReplaceAll(dir, "/", "__")+".json")
			if *update {
				_ = os.MkdirAll(filepath.Dir(golden), 0o755)
				if err := os.WriteFile(golden, got, 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("%v (run go test ./server/core -update)", err)
			}
			if string(got) != string(want) {
				t.Errorf("model differs from %s; run with -update and review the diff", golden)
			}
		})
	}
}

func open(t *testing.T, rel string) *Model {
	t.Helper()
	p, err := NewProject(corpus)
	if err != nil {
		t.Fatal(err)
	}
	m, err := p.Open(rel)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func node(t *testing.T, m *Model, suffix string) *Node {
	t.Helper()
	for i := range m.Nodes {
		if strings.HasSuffix(m.Nodes[i].ID, suffix) {
			return &m.Nodes[i]
		}
	}
	t.Fatalf("no node %s", suffix)
	return nil
}

func edgesFrom(m *Model, holder, attr string) []Edge {
	var out []Edge
	for _, e := range m.Edges {
		if e.Holder == holder && e.Attr == attr {
			out = append(out, e)
		}
	}
	return out
}

func problems(m *Model, substr string) []Problem {
	var out []Problem
	for _, p := range m.Problems {
		if strings.Contains(p.Message, substr) {
			out = append(out, p)
		}
	}
	return out
}

func TestEdgesAndDirection(t *testing.T) {
	m := open(t, "edge/comments-everywhere.alloy")
	src := node(t, m, "/loki.source.file.app")
	if src.Comment != "// Comment owned by the source." {
		t.Errorf("leading comment = %q", src.Comment)
	}
	fwd := edgesFrom(m, src.ID, "forward_to")
	if len(fwd) != 2 || !fwd[0].Push || fwd[0].Source != src.ID || fwd[1].Index != 1 {
		t.Fatalf("forward_to edges = %+v", fwd)
	}
	tg := edgesFrom(m, src.ID, "targets")
	if len(tg) != 1 || tg[0].Push || tg[0].Target != src.ID {
		t.Fatalf("targets edge = %+v", tg)
	}
	// coalesce([], [loki.write.default.receiver]) is an expression with a reference.
	proc := node(t, m, "/loki.process.parse")
	if proc.Attrs[0].Kind != AttrExpr {
		t.Errorf("kind = %s", proc.Attrs[0].Kind)
	}
	if e := edgesFrom(m, proc.ID, "forward_to"); len(e) != 1 || !e[0].Expr {
		t.Errorf("expr edge = %+v", e)
	}
	if fm := node(t, m, "/local.file_match.app"); fm.Attrs[0].Kind != AttrExpr || len(fm.Attrs[0].Refs) != 0 {
		t.Errorf("sys.env path_targets = %+v", fm.Attrs[0])
	}
	if len(m.Problems) != 0 {
		t.Errorf("problems: %+v", m.Problems)
	}
}

func TestModulesNamespace(t *testing.T) {
	m := open(t, "loki-demo/scene-5-end/modules/pipeline.alloy")
	// parse_waf is declared in a sibling file: a custom component with its exports.
	waf := node(t, m, "/parse_waf.default")
	if waf.Origin != OriginCustom || len(waf.Exports) != 1 || waf.Exports[0] != "receiver" {
		t.Fatalf("parse_waf = %+v", waf)
	}
	// log_source forward_to -> parse_waf receiver: pushed, type traced through the declare.
	ls := node(t, m, "/log_source.waf")
	e := edgesFrom(m, ls.ID, "forward_to")
	if len(e) != 1 || !e[0].Push || e[0].Target != waf.ID {
		t.Fatalf("edge = %+v", e)
	}
	// argument.log_dir.value is a pull edge from the argument node.
	e = edgesFrom(m, ls.ID, "log_dir")
	if len(e) != 1 || e[0].Push || !strings.HasSuffix(e[0].Source, "/argument.log_dir") {
		t.Fatalf("log_dir edge = %+v", e)
	}
	if len(m.Problems) != 0 {
		t.Errorf("problems: %+v", m.Problems)
	}

	// Inside a declare: export -> loki.process, loki.process -> argument.
	m = open(t, "loki-demo/scene-5-end/modules/routing.alloy")
	exp := node(t, m, "/export.receiver")
	e = edgesFrom(m, exp.ID, "value")
	if len(e) != 1 || !e[0].Push || e[0].Source != exp.ID {
		t.Fatalf("export edge = %+v", e)
	}
	proc := node(t, m, "/loki.process.default")
	if proc.Parent == "" || len(proc.Blocks) != 4 || proc.Blocks[3].Index != 2 {
		t.Fatalf("process = parent %q, %d blocks", proc.Parent, len(proc.Blocks))
	}
	e = edgesFrom(m, proc.ID, "forward_to")
	if len(e) != 1 || !e[0].Push || !strings.HasSuffix(e[0].Target, "/argument.forward_to") {
		t.Fatalf("forward_to edge = %+v", e)
	}
}

func TestImportedComponent(t *testing.T) {
	m := open(t, "loki-demo/scene-5-end/bootstrap/laptop.alloy")
	mp := node(t, m, "/modules.pipeline.default")
	if mp.Origin != OriginImported {
		t.Errorf("origin = %s", mp.Origin)
	}
	if len(m.Problems) != 0 {
		t.Errorf("problems: %+v", m.Problems)
	}
}

func TestBroken(t *testing.T) {
	cases := map[string]string{
		"broken/syntax-error.alloy":       "expected }",
		"broken/unknown-component.alloy":  "unknown component \"foo.bar\"",
		"broken/dangling-reference.alloy": "\"loki.write.missing.receiver\" does not refer",
		"broken/duplicate-label.alloy":    "declared twice",
	}
	for file, msg := range cases {
		m := open(t, file)
		if len(problems(m, msg)) != 1 {
			t.Errorf("%s: want one problem containing %q, got %+v", file, msg, m.Problems)
		}
	}
}

func TestUTF16Ranges(t *testing.T) {
	m := Analyze(map[string][]byte{"a.alloy": []byte("// Crème brûlée – ü\nloki.write \"x\" {\n\tendpoint {\n\t\turl = \"u\"\n\t}\n}\n")}, []string{"a.alloy"}, "a.alloy")
	n := m.Nodes[0]
	text := []rune(m.Files[0].Text) // all BMP here, so runes == UTF-16 units
	if got := string(text[n.Range.From : n.Range.From+10]); got != "loki.write" || n.Range.Line != 2 {
		t.Errorf("range %+v starts at %q", n.Range, got)
	}
}

func TestOutsideRoot(t *testing.T) {
	p, _ := NewProject(corpus)
	if _, err := p.Open("../README.md"); err == nil {
		t.Error("expected an error for a path outside the root")
	}
}
