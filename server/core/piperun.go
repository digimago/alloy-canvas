package core

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/grafana/alloy/syntax/ast"
	"github.com/grafana/alloy/syntax/parser"
)

// Running a sample through loki.process blocks with the real alloy binary.
//
// The run starts at one block and follows its forward_to into the next
// loki.process blocks (see runChain). Each block's stages are copied into a
// generated config: one loki.process per stage prefix (the first stage, the
// first two, …), each ending in a loki.echo. loki.echo logs every entry it
// receives as JSON, which is read back. Two stages are appended to each of
// those copies to show the extracted map: a stage.template that renders it as
// JSON and a stage.structured_metadata that carries that out. A block that
// forwards to further blocks gets one more copy with all its stages and no
// extras, which feeds their copies, so they receive what the real block
// would send. The first block's copies are fed by a loki.source.api that the
// sample is pushed to. Every input line is tagged with its number in
// structured metadata, so entries can be traced back through all blocks
// (stage.multiline keeps the tag of its first line).

const (
	runLineKey      = "__canvas_line"
	runExtractedKey = "__canvas_extracted"
	// MaxRunLines is the most sample lines one run takes.
	MaxRunLines = 2000
)

// PipelineRunRequest asks to run lines through a loki.process block and the
// blocks it forwards to.
type PipelineRunRequest struct {
	Path   string            `json:"path"`   // the opened file or folder
	Node   string            `json:"node"`   // the loki.process to start at
	Labels map[string]string `json:"labels"` // labels of the sample stream; at least one
	Lines  []string          `json:"lines"`
}

// RunEntry is one entry as it left a stage.
type RunEntry struct {
	Source    int               `json:"source"` // index of the input line it came from, -1 when unknown
	Line      string            `json:"line"`
	Timestamp string            `json:"timestamp"`
	Labels    map[string]string `json:"labels"`
	Metadata  map[string]string `json:"metadata"`
	Extracted map[string]string `json:"extracted"`
}

// RunStage is the output after one stage (and all before it in its block).
type RunStage struct {
	Name    string     `json:"name"`
	Line    int        `json:"line"` // line of the stage in the block's file
	Entries []RunEntry `json:"entries"`
}

// RunBlock is one loki.process block of a run.
type RunBlock struct {
	Node   string     `json:"node"`
	Title  string     `json:"title"` // loki.process "default"
	File   string     `json:"file"`
	Line   int        `json:"line"`
	From   []int      `json:"from"` // blocks of this run that forward to it
	Next   []string   `json:"next"` // where it sends to besides blocks of this run
	Stages []RunStage `json:"stages"`
}

// PipelineRun is the result of a run.
type PipelineRun struct {
	Blocks []RunBlock `json:"blocks"`
	// Error is set when Alloy did not run the blocks; positions in it are
	// file:line:column. ErrorBlock and ErrorLine (in the file) say where the first is.
	Error      string `json:"error,omitempty"`
	ErrorBlock int    `json:"errorBlock"`
	ErrorLine  int    `json:"errorLine,omitempty"`
	Waited     string `json:"waited,omitempty"` // why the run took longer, e.g. for stage.multiline
	Config     string `json:"config"`           // the generated config, for the curious
	Took       int64  `json:"tookMs"`
}

var (
	labelNameRe = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
	runMu       sync.Mutex // one run at a time: each starts an alloy process
)

// segment maps lines of the generated config back to lines of a block's file.
type segment struct {
	genFrom, genTo, fileFrom int
	block                    int
}

type stageText struct {
	name string
	text string
	line int // in the file
}

// blockStages parses one loki.process block and returns its stages. line is
// the line of the block in its file.
func blockStages(block string, line int) ([]stageText, time.Duration, error) {
	f, err := parser.ParseFile("block.alloy", []byte(block))
	if err != nil {
		return nil, 0, &EditError{Msg: "the block does not parse: " + err.Error()}
	}
	if len(f.Body) != 1 {
		return nil, 0, &EditError{Msg: "expected exactly one loki.process block"}
	}
	b, ok := f.Body[0].(*ast.BlockStmt)
	if !ok || b.GetBlockName() != "loki.process" {
		return nil, 0, &EditError{Msg: "only a loki.process block can be run"}
	}
	src := newSource("block.alloy", []byte(block))
	var stages []stageText
	wait := time.Duration(0)
	for _, st := range b.Body {
		sb, ok := st.(*ast.BlockStmt)
		if !ok || !strings.HasPrefix(sb.GetBlockName(), "stage.") {
			continue // forward_to is replaced
		}
		from, to := sb.NamePos.Offset(), sb.RCurlyPos.Offset()+1
		stages = append(stages, stageText{sb.GetBlockName(), block[from:to], line + src.line(from) - 1})
		if sb.GetBlockName() == "stage.multiline" {
			w := 3 * time.Second // Alloy's default max_wait_time
			if m := regexp.MustCompile(`max_wait_time\s*=\s*"([^"]+)"`).FindStringSubmatch(block[from:to]); m != nil {
				if d, err := time.ParseDuration(m[1]); err == nil {
					w = d
				}
			}
			wait = max(wait, w)
		}
	}
	return stages, wait, nil
}

// pipelineConfig builds the config for a chain of blocks and returns it with
// the result skeleton, the line map and how long stage.multiline may hold entries.
func pipelineConfig(chain []chainBlock, port int) (string, []RunBlock, []segment, time.Duration, error) {
	blocks := make([]RunBlock, len(chain))
	stages := make([][]stageText, len(chain))
	wait := time.Duration(0)
	for i, c := range chain {
		st, w, err := blockStages(c.text, c.node.Range.Line)
		if err != nil {
			return "", nil, nil, 0, fmt.Errorf("%s in %s: %w", refName(c.node), c.node.File, err)
		}
		stages[i] = st
		wait = max(wait, w)
		blocks[i] = RunBlock{Node: c.node.ID, Title: refName(c.node), File: c.node.File, Line: c.node.Range.Line,
			From: append([]int{}, c.from...), Next: append([]string{}, c.next...), Stages: make([]RunStage, len(st))}
		for k, s := range st {
			blocks[i].Stages[k] = RunStage{Name: s.name, Line: s.line, Entries: []RunEntry{}}
		}
	}
	// What feeds each block: the copies of its stages and, when it forwards on, its full copy.
	inputs := func(i int) []string {
		var r []string
		for k := range stages[i] {
			r = append(r, fmt.Sprintf("loki.process.canvas_%d_%d.receiver", i+1, k+1))
		}
		if len(stages[i]) == 0 || hasNext(chain, i) {
			r = append(r, fmt.Sprintf("loki.process.canvas_%d_out.receiver", i+1))
		}
		return r
	}

	var out strings.Builder
	line := 1
	write := func(s string) {
		out.WriteString(s)
		line += strings.Count(s, "\n")
	}
	var segs []segment
	copyStages := func(i int, upto int) {
		for _, s := range stages[i][:upto] {
			start := line
			write("\t" + s.text + "\n")
			segs = append(segs, segment{start, line - 1, s.line, i})
		}
	}
	write("// Generated by alloy-canvas to run a sample through loki.process blocks.\n")
	write("logging {\n\tlevel  = \"info\"\n\tformat = \"json\"\n}\n\n")
	write(fmt.Sprintf("loki.source.api \"canvas_sample\" {\n\thttp {\n\t\tlisten_address = \"127.0.0.1\"\n\t\tlisten_port    = %d\n\t}\n\tforward_to = [%s]\n}\n", port, strings.Join(inputs(0), ", ")))
	for i, c := range chain {
		write(fmt.Sprintf("\n// %s in %s\n", refName(c.node), c.node.File))
		for k := range stages[i] {
			write(fmt.Sprintf("loki.process \"canvas_%d_%d\" {\n", i+1, k+1))
			copyStages(i, k+1)
			write(fmt.Sprintf("\tstage.template {\n\t\tsource   = %q\n\t\ttemplate = \"{{ toJson . }}\"\n\t}\n", runExtractedKey))
			write(fmt.Sprintf("\tstage.structured_metadata {\n\t\tvalues = {%s = \"\"}\n\t}\n", runExtractedKey))
			write(fmt.Sprintf("\tforward_to = [loki.echo.canvas_%d_%d.receiver]\n}\n", i+1, k+1))
			write(fmt.Sprintf("loki.echo \"canvas_%d_%d\" { }\n\n", i+1, k+1))
		}
		if len(stages[i]) == 0 || hasNext(chain, i) {
			var next []string
			for j := range chain {
				if containsInt(chain[j].from, i) {
					next = append(next, inputs(j)...)
				}
			}
			write(fmt.Sprintf("loki.process \"canvas_%d_out\" {\n", i+1))
			copyStages(i, len(stages[i]))
			write(fmt.Sprintf("\tforward_to = [%s]\n}\n", strings.Join(next, ", ")))
		}
	}
	return out.String(), blocks, segs, wait, nil
}

func hasNext(chain []chainBlock, i int) bool {
	for _, c := range chain {
		if containsInt(c.from, i) {
			return true
		}
	}
	return false
}

// fileLine maps a line of the generated config to a block and a line of its file.
func fileLine(segs []segment, gen int) (int, int) {
	for _, s := range segs {
		if gen >= s.genFrom && gen <= s.genTo {
			return s.block, s.fileFrom + gen - s.genFrom
		}
	}
	return -1, 0
}

var genPosRe = regexp.MustCompile(`(?:[^\s:"]*pipeline\.alloy):(\d+):(\d+)`)

// RunPipeline runs req.Lines through a loki.process block, and the blocks it
// forwards to, with the project's alloy binary.
func (p *Project) RunPipeline(ctx context.Context, req PipelineRunRequest) (*PipelineRun, error) {
	if len(req.Labels) == 0 {
		return nil, &EditError{Msg: "give the sample at least one label: Loki drops streams without labels"}
	}
	for k := range req.Labels {
		if !labelNameRe.MatchString(k) || strings.HasPrefix(k, "__") {
			return nil, &EditError{Msg: fmt.Sprintf("%q is not a label name that can be used here", k)}
		}
	}
	if len(req.Lines) == 0 {
		return nil, &EditError{Msg: "the sample is empty"}
	}
	if len(req.Lines) > MaxRunLines {
		req.Lines = req.Lines[:MaxRunLines]
	}
	cfg, err := p.LoadConfig()
	if err != nil {
		return nil, err
	}
	if !runMu.TryLock() {
		return nil, &EditError{Msg: "another run is still going; try again in a moment"}
	}
	defer runMu.Unlock()

	start := time.Now()
	apiPort, err := freePort()
	if err != nil {
		return nil, err
	}
	httpPort, err := freePort()
	if err != nil {
		return nil, err
	}
	chain, err := p.runChain(req.Path, req.Node)
	if err != nil {
		return nil, err
	}
	text, blocks, segs, wait, err := pipelineConfig(chain, apiPort)
	if err != nil {
		return nil, err
	}
	run := &PipelineRun{Blocks: blocks, Config: text, ErrorBlock: -1}

	dir, err := os.MkdirTemp("", "alloy-canvas-run-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	cfgPath := dir + "/pipeline.alloy"
	if err := os.WriteFile(cfgPath, []byte(text), 0o600); err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, 20*time.Second+wait)
	defer cancel()
	args := append([]string{"run", "--server.http.listen-addr=127.0.0.1:" + strconv.Itoa(httpPort), "--storage.path=" + dir + "/data", "--disable-reporting"},
		cfg.alloyFlags()...)
	cmd := exec.CommandContext(ctx, p.Alloy, append(args, cfgPath)...)
	cmd.Dir = p.Root
	cmd.Env = os.Environ()
	if cfg.Check != nil {
		// The same environment as the check run, for sys.env in stages.
		for k, val := range cfg.Check.Env {
			cmd.Env = append(cmd.Env, k+"="+strings.ReplaceAll(val, "${root}", p.Root))
		}
	}
	pr, pw := io.Pipe()
	cmd.Stdout = pw
	cmd.Stderr = pw
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("starting %s: %w", p.Alloy, err)
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		pw.Close()
		close(done)
	}()
	defer func() {
		_ = cmd.Process.Kill()
		<-done
	}()

	// Read Alloy's log: entries from the loki.echo components, and errors.
	var (
		mu      sync.Mutex
		lastOut = time.Now()
		errs    []string
		log     bytes.Buffer
	)
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 64<<10), 8<<20)
		for sc.Scan() {
			l := sc.Bytes()
			mu.Lock()
			if log.Len() < 64<<10 {
				log.Write(l)
				log.WriteByte('\n')
			}
			if e, b, k, ok := echoEntry(l); ok && b >= 0 && b < len(run.Blocks) && k >= 0 && k < len(run.Blocks[b].Stages) {
				run.Blocks[b].Stages[k].Entries = append(run.Blocks[b].Stages[k].Entries, e)
				lastOut = time.Now()
			} else if msg := logError(l); msg != "" {
				errs = append(errs, msg)
			}
			mu.Unlock()
		}
		_, _ = io.Copy(io.Discard, pr)
	}()

	fail := func(msg string) (*PipelineRun, error) {
		mu.Lock()
		defer mu.Unlock()
		if len(errs) > 0 {
			msg = errs[0]
		} else if msg == "" {
			msg = lastError(log.String())
		}
		run.Error, run.ErrorBlock, run.ErrorLine = mapLines(msg, segs, chain)
		run.Took = time.Since(start).Milliseconds()
		return run, nil
	}

	// Wait until loki.source.api is ready.
	client := &http.Client{Timeout: 2 * time.Second}
	ready := fmt.Sprintf("http://127.0.0.1:%d/ready", apiPort)
	for {
		select {
		case <-done:
			<-readDone
			return fail("")
		case <-ctx.Done():
			return fail("Alloy did not start in time")
		case <-time.After(50 * time.Millisecond):
		}
		if res, err := client.Get(ready); err == nil {
			res.Body.Close()
			if res.StatusCode == http.StatusOK {
				break
			}
		}
		continue
	}

	// Push the sample as one stream, a millisecond apart, each line tagged.
	base := time.Now().Add(-time.Duration(len(req.Lines)) * time.Millisecond)
	values := make([][]any, len(req.Lines))
	for i, l := range req.Lines {
		values[i] = []any{strconv.FormatInt(base.Add(time.Duration(i)*time.Millisecond).UnixNano(), 10), l, map[string]string{runLineKey: strconv.Itoa(i)}}
	}
	body, _ := json.Marshal(map[string]any{"streams": []any{map[string]any{"stream": req.Labels, "values": values}}})
	pushed := time.Now()
	res, err := client.Post(fmt.Sprintf("http://127.0.0.1:%d/loki/api/v1/push", apiPort), "application/json", bytes.NewReader(body))
	if err != nil {
		return fail("pushing the sample to Alloy failed: " + err.Error())
	}
	msg, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	res.Body.Close()
	if res.StatusCode >= 300 {
		return fail(fmt.Sprintf("Alloy refused the sample (%d): %s", res.StatusCode, strings.TrimSpace(string(msg))))
	}

	// Collect until nothing new arrives for a while; stage.multiline holds its
	// last entry until max_wait_time has passed.
	minWait := 300 * time.Millisecond
	if wait > 0 {
		minWait = wait + 500*time.Millisecond
		run.Waited = fmt.Sprintf("waited %s for stage.multiline to flush its last entry", wait)
	}
	for {
		select {
		case <-done:
			<-readDone
			if len(errs) > 0 {
				return fail("")
			}
		case <-ctx.Done():
		case <-time.After(100 * time.Millisecond):
			mu.Lock()
			idle := time.Since(lastOut)
			mu.Unlock()
			if time.Since(pushed) < minWait || idle < 500*time.Millisecond {
				continue
			}
		}
		break
	}
	_ = cmd.Process.Kill()
	<-done
	<-readDone
	mu.Lock()
	defer mu.Unlock()
	if len(errs) > 0 && countEntries(run) == 0 {
		run.Error, run.ErrorBlock, run.ErrorLine = mapLines(errs[0], segs, chain)
	}
	run.Took = time.Since(start).Milliseconds()
	return run, nil
}

func countEntries(r *PipelineRun) int {
	n := 0
	for _, b := range r.Blocks {
		for _, s := range b.Stages {
			n += len(s.Entries)
		}
	}
	return n
}

// mapLines rewrites positions in the generated config as file:line:column of
// the blocks, and returns the block and file line of the first.
func mapLines(msg string, segs []segment, chain []chainBlock) (string, int, int) {
	block, first := -1, 0
	out := genPosRe.ReplaceAllStringFunc(msg, func(m string) string {
		sm := genPosRe.FindStringSubmatch(m)
		gen, _ := strconv.Atoi(sm[1])
		if b, l := fileLine(segs, gen); b >= 0 {
			if block < 0 {
				block, first = b, l
			}
			return fmt.Sprintf("%s:%d:%s", chain[b].node.File, l, sm[2])
		}
		return "the generated config"
	})
	return out, block, first
}

// echoEntry parses a loki.echo log line: the block and stage (0-based) of the
// copy it came from, and the entry.
func echoEntry(l []byte) (RunEntry, int, int, bool) {
	if !bytes.Contains(l, []byte(`"received log entry"`)) {
		return RunEntry{}, 0, 0, false
	}
	var rec struct {
		Component string `json:"component_id"`
		Labels    string `json:"labels"`
		Entry     string `json:"entry"`
		Timestamp string `json:"entry_timestamp"`
		Metadata  string `json:"structured_metadata"`
	}
	if json.Unmarshal(l, &rec) != nil || !strings.HasPrefix(rec.Component, "loki.echo.canvas_") {
		return RunEntry{}, 0, 0, false
	}
	bs, ks, _ := strings.Cut(strings.TrimPrefix(rec.Component, "loki.echo.canvas_"), "_")
	block, err1 := strconv.Atoi(bs)
	stage, err2 := strconv.Atoi(ks)
	if err1 != nil || err2 != nil {
		return RunEntry{}, 0, 0, false
	}
	e := RunEntry{Source: -1, Line: rec.Entry, Timestamp: rec.Timestamp, Labels: parseLabels(rec.Labels), Metadata: map[string]string{}, Extracted: map[string]string{}}
	meta := map[string]string{}
	_ = json.Unmarshal([]byte(rec.Metadata), &meta)
	for k, v := range meta {
		switch k {
		case runLineKey:
			if n, err := strconv.Atoi(v); err == nil {
				e.Source = n
			}
		case runExtractedKey:
			var ex map[string]any
			if json.Unmarshal([]byte(v), &ex) == nil {
				for ek, ev := range ex {
					if ek == "Entry" || ek == "Value" || ek == runExtractedKey {
						continue
					}
					if s, ok := ev.(string); ok {
						e.Extracted[ek] = s
					} else {
						b, _ := json.Marshal(ev)
						e.Extracted[ek] = string(b)
					}
				}
			}
		default:
			e.Metadata[k] = v
		}
	}
	return e, block - 1, stage - 1, true
}

// parseLabels reads a label set as Alloy prints it: {a="x", b="y"}.
func parseLabels(s string) map[string]string {
	out := map[string]string{}
	s = strings.TrimSpace(s)
	s = strings.TrimSuffix(strings.TrimPrefix(s, "{"), "}")
	for len(s) > 0 {
		s = strings.TrimLeft(s, ", ")
		eq := strings.Index(s, "=")
		if eq <= 0 || eq+1 >= len(s) || s[eq+1] != '"' {
			break
		}
		name := strings.TrimSpace(s[:eq])
		rest := s[eq+1:]
		// Find the closing quote, skipping escaped ones.
		end := 1
		for end < len(rest) && rest[end] != '"' {
			if rest[end] == '\\' {
				end++
			}
			end++
		}
		if end >= len(rest) {
			break
		}
		v, err := strconv.Unquote(rest[:end+1])
		if err != nil {
			v = rest[1:end]
		}
		out[name] = v
		s = rest[end+1:]
	}
	return out
}

// logError returns the message of an error line in Alloy's log (JSON or logfmt), or "".
func logError(l []byte) string {
	if bytes.HasPrefix(l, []byte("Error: ")) {
		return string(bytes.TrimPrefix(l, []byte("Error: ")))
	}
	if bytes.HasPrefix(l, []byte("{")) {
		var rec map[string]any
		if json.Unmarshal(l, &rec) != nil || rec["level"] != "error" {
			return ""
		}
		msg, _ := rec["msg"].(string)
		if e, ok := rec["err"].(string); ok {
			msg += ": " + e
		}
		return msg
	}
	if bytes.Contains(l, []byte("level=error")) {
		if m := checkErrRe.FindSubmatch(l); m != nil {
			return strings.ReplaceAll(string(m[2]), `\"`, `"`)
		}
		return string(l)
	}
	return ""
}
