package core

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// A chain: first → (into the tag module) inner → (back out) last → loki.write.
const runMain = `declare "tag" {
	argument "forward_to" { }

	export "receiver" {
		value = loki.process.inner.receiver
	}

	loki.process "inner" {
		stage.static_labels {
			values = {tagged = "yes"}
		}
		forward_to = argument.forward_to.value
	}
}

loki.process "first" {
	// Fields first.
	stage.regex {
		expression = ` + "`src=(?P<src>\\S+) act=(?P<act>\\S+)`" + `
	}

	stage.labels {
		values = {act = ""}
	}
	forward_to = [tag.default.receiver]
}

tag "default" {
	forward_to = [loki.process.last.receiver]
}

loki.process "last" {
	stage.drop {
		source     = "act"
		expression = "allow"
	}
	forward_to = [loki.write.out.receiver]
}

loki.write "out" {
	endpoint {
		url = "http://127.0.0.1:1/loki/api/v1/push"
	}
}
`

const (
	idFirst    = "file:main.alloy/loki.process.first"
	idInnerDef = "declare:tag/loki.process.inner"
	idInnerRun = "file:main.alloy/tag.default" + ExpandSep + "declare:tag/loki.process.inner"
	idLast     = "file:main.alloy/loki.process.last"
)

func runProject(t *testing.T, main string) *Project {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.alloy"), []byte(main), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := NewProject(dir)
	if err != nil {
		t.Fatal(err)
	}
	p.LayoutDir = t.TempDir()
	return p
}

func TestRunChain(t *testing.T) {
	p := runProject(t, runMain)
	ids := func(c []chainBlock) string {
		var s []string
		for _, b := range c {
			s = append(s, b.node.ID)
		}
		return strings.Join(s, " → ")
	}

	chain, err := p.runChain("main.alloy", idFirst)
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(chain); got != idFirst+" → "+idInnerRun+" → "+idLast {
		t.Fatalf("chain from first: %s", got)
	}
	if chain[1].from[0] != 0 || chain[2].from[0] != 1 || len(chain[2].next) != 1 || !strings.Contains(chain[2].next[0], `loki.write "out"`) {
		t.Fatalf("links: %+v / %+v", chain[1], chain[2])
	}
	if !strings.HasPrefix(chain[0].text, `loki.process "first" {`) || !strings.HasSuffix(chain[0].text, "}") {
		t.Fatalf("block text: %q", chain[0].text)
	}

	// From the expanded view, the module's block continues where its instance sends to.
	chain, err = p.runChain("main.alloy", idInnerRun)
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(chain); got != idInnerRun+" → "+idLast {
		t.Fatalf("chain from the instance: %s", got)
	}

	// From the module definition, its forward_to argument is where the chain ends.
	chain, err = p.runChain("main.alloy", idInnerDef)
	if err != nil {
		t.Fatal(err)
	}
	if len(chain) != 1 || len(chain[0].next) != 1 || !strings.Contains(chain[0].next[0], `argument "forward_to" of the module`) {
		t.Fatalf("chain from the definition: %s %v", ids(chain), chain[0].next)
	}

	if _, err := p.runChain("main.alloy", "file:main.alloy/loki.write.out"); err == nil {
		t.Fatal("a loki.write cannot be run")
	}
}

func TestPipelineConfig(t *testing.T) {
	p := runProject(t, runMain)
	chain, err := p.runChain("main.alloy", idFirst)
	if err != nil {
		t.Fatal(err)
	}
	text, blocks, segs, wait, err := pipelineConfig(chain, 4000)
	if err != nil {
		t.Fatal(err)
	}
	if wait != 0 || len(blocks) != 3 || blocks[0].Stages[0].Name != "stage.regex" || blocks[0].Stages[0].Line != 18 || blocks[2].Stages[0].Line != 33 {
		t.Fatalf("blocks: %+v", blocks)
	}
	for _, want := range []string{
		"forward_to = [loki.process.canvas_1_1.receiver, loki.process.canvas_1_2.receiver, loki.process.canvas_1_out.receiver]",
		"forward_to = [loki.process.canvas_2_1.receiver, loki.process.canvas_2_out.receiver]",
		"forward_to = [loki.process.canvas_3_1.receiver]",
		"listen_port    = 4000",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("config lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "argument.forward_to") || strings.Contains(text, "loki.write") || strings.Contains(text, "canvas_3_out") {
		t.Fatalf("config:\n%s", text)
	}
	// The expression line of stage.regex in a copy maps back to line 19 of main.alloy.
	for i, l := range strings.Split(text, "\n") {
		if strings.Contains(l, "expression = `src=") {
			if b, fl := fileLine(segs, i+1); b != 0 || fl != 19 {
				t.Fatalf("line map: %d → block %d line %d", i+1, b, fl)
			}
			msg, b, fl := mapLines("/tmp/x/pipeline.alloy:"+strconv.Itoa(i+1)+":3: bad", segs, chain)
			if msg != "main.alloy:19:3: bad" || b != 0 || fl != 19 {
				t.Fatalf("mapLines: %q %d %d", msg, b, fl)
			}
			break
		}
	}

	if _, w, _ := blockStages("loki.process \"m\" {\n\tstage.multiline {\n\t\tfirstline = \"^x\"\n\t\tmax_wait_time = \"700ms\"\n\t}\n\tforward_to = []\n}", 1); w.String() != "700ms" {
		t.Fatalf("multiline wait %s", w)
	}
	for _, bad := range []string{`loki.write "x" { }`, "loki.process \"a\" {\n stage.json {"} {
		if _, _, err := blockStages(bad, 1); err == nil {
			t.Fatalf("no error for %q", bad)
		}
	}
}

func TestParseLabels(t *testing.T) {
	got := parseLabels(`{act="de\"ny", service="fw", path="C:\\logs"}`)
	if got["act"] != `de"ny` || got["service"] != "fw" || got["path"] != `C:\logs` || len(got) != 3 {
		t.Fatalf("%v", got)
	}
	if len(parseLabels("{}")) != 0 {
		t.Fatal("empty")
	}
}

func TestRunPipeline(t *testing.T) {
	needTool(t, "alloy")
	p := runProject(t, runMain)
	run, err := p.RunPipeline(context.Background(), PipelineRunRequest{
		Path:   "main.alloy",
		Node:   idFirst,
		Labels: map[string]string{"service": "fw"},
		Lines:  []string{"src=10.0.0.1 act=deny", "src=10.0.0.2 act=allow", "no fields"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if run.Error != "" {
		t.Fatalf("error: %s\n%s", run.Error, run.Config)
	}
	count := func(b, k int) int { return len(run.Blocks[b].Stages[k].Entries) }
	if count(0, 0) != 3 || count(0, 1) != 3 || count(1, 0) != 3 || count(2, 0) != 2 {
		t.Fatalf("entries: %d %d %d %d\n%s", count(0, 0), count(0, 1), count(1, 0), count(2, 0), run.Config)
	}
	for _, e := range run.Blocks[2].Stages[0].Entries {
		// The label from the first block and the one from the module both arrive.
		if e.Source == 0 && (e.Labels["act"] != "deny" || e.Labels["tagged"] != "yes" || e.Labels["service"] != "fw") {
			t.Fatalf("labels in the last block: %+v", e)
		}
		if e.Source == 1 {
			t.Fatal("stage.drop should have dropped the allow line")
		}
		if len(e.Metadata) != 0 {
			t.Fatalf("debug metadata leaked into the next block: %v", e.Metadata)
		}
	}
	found := false
	for _, e := range run.Blocks[0].Stages[0].Entries {
		if e.Source == 0 {
			found = e.Extracted["src"] == "10.0.0.1"
		}
	}
	if !found {
		t.Fatalf("extracted after stage.regex: %+v", run.Blocks[0].Stages[0].Entries)
	}

	// An error in a stage is reported at its line in the file.
	bad := strings.Replace(runMain, `values = {act = ""}`, `values = {act = nope.value}`, 1)
	p = runProject(t, bad)
	run, err = p.RunPipeline(context.Background(), PipelineRunRequest{Path: "main.alloy", Node: idFirst, Labels: map[string]string{"job": "x"}, Lines: []string{"a"}})
	if err != nil {
		t.Fatal(err)
	}
	if run.Error == "" || run.ErrorBlock != 0 || run.ErrorLine != 23 || !strings.Contains(run.Error, "main.alloy:23:") {
		t.Fatalf("want an error at main.alloy:23, got block %d line %d: %q", run.ErrorBlock, run.ErrorLine, run.Error)
	}

	if _, err := p.RunPipeline(context.Background(), PipelineRunRequest{Path: "main.alloy", Node: idFirst, Lines: []string{"a"}}); err == nil {
		t.Fatal("no labels should be refused")
	}
}
