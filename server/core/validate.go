package core

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/grafana/alloy/syntax/ast"
	"github.com/grafana/alloy/syntax/parser"
)

// Validation is the result of checking the whole project on disk.
type Validation struct {
	OK       bool      `json:"ok"` // no errors (warnings allowed)
	Steps    []Step    `json:"steps"`
	Problems []Problem `json:"problems"`
}

// Step is one stage of a validation run.
type Step struct {
	Name    string `json:"name"`   // syntax, validate, check
	Status  string `json:"status"` // ok, failed, skipped
	Detail  string `json:"detail,omitempty"`
	Seconds string `json:"seconds,omitempty"`
}

// Validate checks every .alloy file of the project in three steps:
//  1. syntax: parse each file (the same parser and printer as alloy fmt;
//     spike S1) and warn about files alloy fmt would change;
//  2. validate: alloy validate on each root config (a file with blocks other
//     than declare);
//  3. check: run the configured check config with a real Alloy until it is
//     ready, which also loads the imported modules.
//
// Steps 2 and 3 run only when step 1 found no errors.
func (p *Project) Validate(ctx context.Context) (*Validation, error) {
	cfg, err := p.LoadConfig()
	if err != nil {
		return nil, err
	}
	files, err := p.readAll()
	if err != nil {
		return nil, err
	}
	v := &Validation{Problems: []Problem{}}
	sources := map[string]*source{}
	for f, b := range files {
		sources[f] = newSource(f, b)
	}

	// 1. syntax
	start := time.Now()
	var roots []string
	names := sortedKeys(files)
	for _, f := range names {
		s := sources[f]
		af, err := parser.ParseFile(f, files[f])
		if err != nil {
			v.Problems = append(v.Problems, diagProblems(s, err)...)
			continue
		}
		for _, c := range deprecatedCalls(af) {
			v.Problems = append(v.Problems, Problem{
				Severity: "warning", Message: deprecationMessage(c), File: f, Range: s.rng(c.From, c.To),
				Code: ProblemDeprecatedStdlib, Fix: &Fix{Old: c.Old, New: c.New},
			})
		}
		if out, err := Format(f, files[f]); err == nil && !bytes.Equal(out, files[f]) {
			v.Problems = append(v.Problems, Problem{Severity: "warning", Message: "not formatted: alloy fmt would change this file", File: f, Range: s.rng(0, 0)})
		}
		if isRootConfig(af.Body) {
			roots = append(roots, f)
		}
	}
	syntaxOK := !hasErrors(v.Problems)
	v.Steps = append(v.Steps, step("syntax", syntaxOK, fmt.Sprintf("%d files", len(files)), start))
	if !syntaxOK {
		v.Steps = append(v.Steps, Step{Name: "validate", Status: "skipped", Detail: "fix the syntax errors first"})
		if cfg.Check != nil {
			v.Steps = append(v.Steps, Step{Name: "check", Status: "skipped", Detail: "fix the syntax errors first"})
		}
		return v, nil
	}

	// 2. alloy validate on root configs
	start = time.Now()
	before := len(v.Problems)
	for _, f := range roots {
		cmd := exec.CommandContext(ctx, p.Alloy, append(append([]string{"validate"}, cfg.alloyFlags()...), f)...)
		cmd.Dir = p.Root
		out, err := cmd.CombinedOutput()
		if err == nil {
			continue
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		ps := alloyErrors(string(out), sources)
		v.Problems = append(v.Problems, alloyWarnings(string(out), sources)...)
		// alloy validate also fails on warnings alone (deprecated functions, for
		// one); Alloy itself runs such a config, so those are no errors.
		if len(ps) == 0 && onlyWarnings(string(out)) {
			continue
		}
		if len(ps) == 0 {
			ps = []Problem{{Severity: "error", Message: "alloy validate: " + firstLine(string(out), err), File: f}}
		}
		v.Problems = append(v.Problems, ps...)
	}
	v.Steps = append(v.Steps, step("validate", !hasErrors(v.Problems[before:]), fmt.Sprintf("%d root configs", len(roots)), start))

	// 3. the check run
	if cfg.Check != nil {
		start = time.Now()
		before = len(v.Problems)
		detail, err := p.runCheck(ctx, cfg, sources, &v.Problems)
		if err != nil {
			return nil, err
		}
		v.Steps = append(v.Steps, step("check", !hasErrors(v.Problems[before:]), detail, start))
	} else {
		v.Steps = append(v.Steps, Step{Name: "check", Status: "skipped", Detail: "no check configured in " + ConfigFile})
	}
	v.OK = !hasErrors(v.Problems)
	return v, nil
}

func step(name string, ok bool, detail string, start time.Time) Step {
	st := Step{Name: name, Status: "ok", Detail: detail, Seconds: strconv.FormatFloat(time.Since(start).Seconds(), 'f', 1, 64)}
	if !ok {
		st.Status = "failed"
	}
	return st
}

func hasErrors(ps []Problem) bool {
	for _, p := range ps {
		if p.Severity == "error" {
			return true
		}
	}
	return false
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// isRootConfig: a file that Alloy would run itself, not only a module of declares.
func isRootConfig(body ast.Body) bool {
	for _, st := range body {
		if b, ok := st.(*ast.BlockStmt); !ok || b.GetBlockName() != "declare" {
			return true
		}
	}
	return false
}

func firstLine(out string, err error) string {
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return strings.TrimPrefix(l, "Error: ")
		}
	}
	return err.Error()
}

// "Error: modules/a.alloy:3:16: component ... does not exist"
var alloyErrRe = regexp.MustCompile(`(?m)^Error: (.+?):(\d+):(\d+): (.+)$`)

var alloyWarnRe = regexp.MustCompile(`(?m)^Warning: (.+?):(\d+):(\d+): (.+)$`)

// alloyWarnings are alloy validate's warnings, at their place. Those about
// deprecated functions are left out: the syntax step reports them, with a fix.
func alloyWarnings(out string, sources map[string]*source) []Problem {
	var ps []Problem
	for _, m := range alloyWarnRe.FindAllStringSubmatch(out, -1) {
		if strings.Contains(m[4], "stdlib function is deprecated") {
			continue
		}
		line, _ := strconv.Atoi(m[2])
		col, _ := strconv.Atoi(m[3])
		p := problemAt(sources, path.Clean(filepath.ToSlash(m[1])), line, col, m[4])
		p.Severity = "warning"
		ps = append(ps, p)
	}
	return ps
}

// onlyWarnings reports whether alloy validate failed for warnings alone: it
// printed warnings and no error other than its closing "validation failed".
func onlyWarnings(out string) bool {
	if !alloyWarnRe.MatchString(out) {
		return false
	}
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "Error:") && strings.TrimSpace(l) != "Error: validation failed" {
			return false
		}
	}
	return true
}

func alloyErrors(out string, sources map[string]*source) []Problem {
	var ps []Problem
	for _, m := range alloyErrRe.FindAllStringSubmatch(out, -1) {
		line, _ := strconv.Atoi(m[2])
		col, _ := strconv.Atoi(m[3])
		ps = append(ps, problemAt(sources, path.Clean(filepath.ToSlash(m[1])), line, col, m[4]))
	}
	return ps
}

// problemAt makes an error problem at line:col (1-based, bytes) of a file.
func problemAt(sources map[string]*source, file string, line, col int, msg string) Problem {
	p := Problem{Severity: "error", Message: msg, File: file}
	s := sources[file]
	if s == nil || line < 1 || line > len(s.lines) {
		p.Range.Line = line
		return p
	}
	off := s.lines[line-1] + max(col-1, 0)
	end := off + 1
	// Underline to the end of the word.
	for end < len(s.src) && end-off < 120 && !strings.ContainsRune(" \t\n,()[]{}=", rune(s.src[end])) {
		end++
	}
	p.Range = s.rng(off, end)
	return p
}

// ---------- the check run ----------

// level=error msg="failed to evaluate config" ... node=parse_app.default err="modules:42:16: ..."
var (
	checkErrRe = regexp.MustCompile(`level=error msg="failed to (?:parse|process|evaluate)[^"]*".*?(?: node=(\S+))? err="((?:[^"\\]|\\.)*)"`)
	posRe      = regexp.MustCompile(`([^\s:]+):(\d+):(\d+): (.*)$`)
	moreRe     = regexp.MustCompile(` \(and \d+ more diagnostics\)$`)
)

func (p *Project) runCheck(ctx context.Context, cfg *Config, sources map[string]*source, problems *[]Problem) (string, error) {
	timeout := 30 * time.Second
	if cfg.Check.Timeout != "" {
		timeout, _ = time.ParseDuration(cfg.Check.Timeout)
	}
	port, err := freePort()
	if err != nil {
		return "", err
	}
	storage, err := os.MkdirTemp("", "alloy-canvas-check-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(storage)

	ctx, cancel := context.WithTimeout(ctx, timeout+5*time.Second)
	defer cancel()
	args := append([]string{"run", "--server.http.listen-addr=127.0.0.1:" + strconv.Itoa(port), "--storage.path=" + storage},
		cfg.alloyFlags()...)
	args = append(args, cfg.Check.Config)
	cmd := exec.CommandContext(ctx, p.Alloy, args...)
	cmd.Dir = p.Root
	cmd.Env = os.Environ()
	for k, val := range cfg.Check.Env {
		cmd.Env = append(cmd.Env, k+"="+strings.ReplaceAll(val, "${root}", p.Root))
	}
	var log bytes.Buffer
	cmd.Stdout = &log
	cmd.Stderr = &log
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("starting %s: %w", p.Alloy, err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	ready := "http://127.0.0.1:" + strconv.Itoa(port) + "/-/ready"
	client := &http.Client{Timeout: time.Second}
	deadline := time.After(timeout)
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-done:
			// Alloy stops when the first load fails.
			ps := checkErrors(log.String(), sources, p)
			if len(ps) == 0 {
				ps = []Problem{{Severity: "error", Message: "the check config did not load: " + lastError(log.String())}}
			}
			*problems = append(*problems, ps...)
			return cfg.Check.Config + " did not load", nil
		case <-deadline:
			_ = cmd.Process.Kill()
			<-done
			*problems = append(*problems, Problem{Severity: "error", Message: fmt.Sprintf("the check config was not ready after %s", timeout)})
			return "timed out", nil
		case <-ctx.Done():
			_ = cmd.Process.Kill()
			<-done
			return "", ctx.Err()
		case <-tick.C:
			res, err := client.Get(ready)
			if err != nil {
				continue
			}
			res.Body.Close()
			if res.StatusCode == http.StatusOK {
				_ = cmd.Process.Kill()
				<-done
				return cfg.Check.Config + " loaded", nil
			}
		}
	}
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

func lastError(log string) string {
	lines := strings.Split(strings.TrimSpace(log), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.HasPrefix(lines[i], "Error: ") {
			return strings.TrimPrefix(lines[i], "Error: ")
		}
	}
	if len(lines) > 0 {
		return lines[len(lines)-1]
	}
	return "no output"
}

// checkErrors maps errors in the Alloy log back to files. Errors inside an
// imported module name the import (modules:42:16), not the file, so they are
// placed through the custom component that failed (node=parse_app.default →
// the file that declares parse_app).
func checkErrors(log string, sources map[string]*source, p *Project) []Problem {
	declFile := map[string]string{}
	if m, err := p.Open("."); err == nil {
		for _, d := range m.Declares {
			declFile[d.Name] = d.File
		}
	}
	seen := map[string]bool{}
	var out, summary []Problem
	for _, m := range checkErrRe.FindAllStringSubmatch(log, -1) {
		node := m[1]
		msg, err := strconv.Unquote(`"` + m[2] + `"`)
		if err != nil {
			msg = m[2]
		}
		isSummary := moreRe.MatchString(msg)
		msg = moreRe.ReplaceAllString(msg, "")
		var pr Problem
		if pm := posRe.FindStringSubmatch(msg); pm != nil {
			line, _ := strconv.Atoi(pm[2])
			col, _ := strconv.Atoi(pm[3])
			file := path.Clean(filepath.ToSlash(pm[1]))
			if sources[file] == nil {
				// An import label: find the file through the failing component.
				if i := strings.LastIndex(node, "."); i > 0 {
					file = declFile[node[:i]]
				} else {
					file = ""
				}
			}
			text := cleanMsg(strings.TrimSpace(msg[:strings.Index(msg, pm[0])]) + " " + pm[4])
			pr = problemAt(sources, file, line, col, text)
		} else {
			pr = Problem{Severity: "error", Message: cleanMsg(msg)}
		}
		if node != "" {
			pr.Message += " (in " + node + ")"
		}
		key := pr.File + ":" + strconv.Itoa(pr.Range.Line) + ":" + pr.Message
		if seen[key] {
			continue
		}
		seen[key] = true
		if isSummary {
			summary = append(summary, pr)
		} else {
			out = append(out, pr)
		}
	}
	if len(out) == 0 {
		out = summary
	}
	// The same error is logged once per nesting level; keep the placed ones.
	placed := map[string]bool{}
	for _, pr := range out {
		if pr.File != "" {
			placed[msgCore(pr.Message)] = true
		}
	}
	kept := out[:0]
	for _, pr := range out {
		if pr.File == "" && placed[msgCore(pr.Message)] {
			continue
		}
		kept = append(kept, pr)
	}
	return kept
}

var wrapperRe = regexp.MustCompile(`^(?:(?:Failed to build component|failed to build component|building component|decoding configuration|updating custom component|loading custom component controller):\s*)+`)

// cleanMsg drops the wrappers Alloy puts around an error.
func cleanMsg(m string) string { return wrapperRe.ReplaceAllString(strings.TrimSpace(m), "") }

// msgCore is a message without the "(in node)" suffix, for comparing.
func msgCore(m string) string {
	if i := strings.LastIndex(m, " (in "); i > 0 {
		m = m[:i]
	}
	return m
}
