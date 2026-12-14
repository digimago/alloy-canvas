package core

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// checkConfig is the loki-demo "make check" setup as an alloy-canvas.json.
const checkConfig = `{
  "check": {
    "config": "bootstrap/check.alloy",
    "env": {"MODULES_DIR": "${root}/modules", "LOKI_URL": "http://127.0.0.1:9", "LOKI_USERNAME": "x", "LOKI_PASSWORD": "x"}
  },
  "deploy": {"branch": "demo", "collectorUrl": "http://127.0.0.1:12345"}
}
`

func needTool(t *testing.T, name string) {
	t.Helper()
	if _, err := exec.LookPath(name); err != nil {
		t.Skipf("%s not on PATH", name)
	}
}

// demoProject copies the loki-demo scene into a temp dir with the check config.
func demoProject(t *testing.T) (string, *Project) {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(corpus, "loki-demo", "scene-5-end")
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dir, rel), 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, rel), b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	write(t, dir, ConfigFile, checkConfig)
	p, err := NewProject(dir)
	if err != nil {
		t.Fatal(err)
	}
	return dir, p
}

func write(t *testing.T, dir, rel, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, rel), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func edit(t *testing.T, dir, rel, old, new string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, rel))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), old) {
		t.Fatalf("%s does not contain %q", rel, old)
	}
	write(t, dir, rel, strings.Replace(string(b), old, new, 1))
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func stepStatus(v *Validation, name string) string {
	for _, s := range v.Steps {
		if s.Name == name {
			return s.Status
		}
	}
	return ""
}

func TestValidate(t *testing.T) {
	needTool(t, "alloy")
	ctx := context.Background()
	dir, p := demoProject(t)

	v, err := p.Validate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !v.OK || stepStatus(v, "check") != "ok" || stepStatus(v, "validate") != "ok" {
		t.Fatalf("clean project: %+v", v)
	}

	// A broken reference inside a module: only the check run finds it, and
	// the problem points into the file that declares the failing component.
	edit(t, dir, "modules/parse_common.alloy", "forward_to = argument.forward_to.value", "forward_to = loki.nope.x.receiver")
	v, err = p.Validate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if v.OK || stepStatus(v, "validate") != "ok" || stepStatus(v, "check") != "failed" {
		t.Fatalf("broken module: %+v", v)
	}
	found := false
	for _, pr := range v.Problems {
		if pr.File == "modules/parse_common.alloy" && strings.Contains(pr.Message, "loki.nope.x.receiver") && pr.Range.Line > 0 {
			found = true
		}
	}
	if !found {
		t.Fatalf("no problem placed in parse_common.alloy: %+v", v.Problems)
	}

	// A syntax error stops before running Alloy.
	edit(t, dir, "modules/parse_common.alloy", "loki.nope.x.receiver", "argument.forward_to.value")
	write(t, dir, "modules/broken.alloy", "declare \"x\" {\n")
	v, _ = p.Validate(ctx)
	if v.OK || stepStatus(v, "syntax") != "failed" || stepStatus(v, "check") != "skipped" {
		t.Fatalf("syntax error: %+v", v)
	}
	os.Remove(filepath.Join(dir, "modules/broken.alloy"))

	// Not formatted is a warning, not an error.
	edit(t, dir, "bootstrap/homelab.alloy", "\n", "\n\n\n")
	v, _ = p.Validate(ctx)
	if !v.OK || len(v.Problems) != 1 || v.Problems[0].Severity != "warning" {
		t.Fatalf("unformatted: %+v", v)
	}

	// alloy validate on a root config.
	edit(t, dir, "bootstrap/homelab.alloy", "\n\n\n", "\n")
	write(t, dir, "bootstrap/extra.alloy", "loki.source.file \"x\" {\n\ttargets    = []\n\tforward_to = [loki.write.missing.receiver]\n}\n")
	v, _ = p.Validate(ctx)
	if v.OK || stepStatus(v, "validate") != "failed" {
		t.Fatalf("root config: %+v", v)
	}
	if v.Problems[0].File != "bootstrap/extra.alloy" || v.Problems[0].Range.Line != 3 {
		t.Fatalf("root config problem: %+v", v.Problems[0])
	}
}

// deployRepo makes a bare "remote" and a clone of it holding the demo project
// on branch demo, pushed once.
func deployRepo(t *testing.T) (remote, dir string, p *Project) {
	t.Helper()
	needTool(t, "git")
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_AUTHOR_NAME", "test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
	remote = filepath.Join(t.TempDir(), "remote.git")
	gitIn(t, filepath.Dir(remote), "init", "-q", "--bare", "-b", "demo", remote)
	dir, p = demoProject(t)
	gitIn(t, dir, "init", "-q", "-b", "demo")
	gitIn(t, dir, "remote", "add", "origin", remote)
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", "start")
	gitIn(t, dir, "push", "-q", "origin", "demo")
	return remote, dir, p
}

func TestDeploy(t *testing.T) {
	needTool(t, "alloy")
	ctx := context.Background()
	remote, dir, p := deployRepo(t)

	st, err := p.GitStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Repo || st.Branch != "demo" || st.Target != "demo" || st.Problem != "" || len(st.Changes) != 0 || st.Ahead != 0 {
		t.Fatalf("clean status: %+v", st)
	}
	if _, err := p.Deploy(ctx, "nothing"); err == nil {
		t.Fatal("deploy without changes should fail")
	}

	// Change a module, add a layout in the repository (an old one) and an unrelated file.
	edit(t, dir, "modules/output.alloy", `"collector"`, `"collector_name"`)
	edit(t, dir, "modules/output.alloy", "argument.collector.value", "argument.collector_name.value")
	edit(t, dir, "modules/pipeline.alloy", "collector = argument.collector.value", "collector_name = argument.collector.value")
	write(t, dir, "modules/output.alloy.canvas.json", `{"version":1,"nodes":{}}`+"\n")
	write(t, dir, "notes.txt", "not deployed\n")
	st, _ = p.GitStatus(ctx)
	got := map[string]bool{}
	for _, c := range st.Changes {
		got[c.Path] = c.Deployable
	}
	_, listed := got["modules/output.alloy.canvas.json"]
	if !got["modules/output.alloy"] || listed || got["notes.txt"] {
		t.Fatalf("changes: %+v", st.Changes)
	}
	for _, c := range st.Changes {
		if c.Path == "modules/output.alloy" && (!strings.Contains(c.Before, `"collector"`) || !strings.Contains(c.After, `"collector_name"`)) {
			t.Fatalf("diff texts: %+v", c)
		}
	}

	res, err := p.Deploy(ctx, "Rename the collector argument")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Pushed || res.Commit == nil || res.Commit.Subject != "Rename the collector argument" || res.CollectorURL == "" {
		t.Fatalf("result: %+v", res)
	}
	if h := gitIn(t, remote, "rev-parse", "refs/heads/demo"); h != res.Commit.Hash {
		t.Fatalf("remote demo is %s, want %s", h, res.Commit.Hash)
	}
	if tags := gitIn(t, remote, "tag"); tags != "" {
		t.Fatalf("tags were pushed: %q", tags)
	}
	if files := gitIn(t, dir, "show", "--name-only", "--format=", "HEAD"); strings.Contains(files, "notes.txt") || strings.Contains(files, "canvas.json") {
		t.Fatalf("committed files: %s", files)
	}

	// A broken module is refused before anything is committed.
	edit(t, dir, "modules/output.alloy", "argument.collector_name.value", "argument.nope.value")
	head := gitIn(t, dir, "rev-parse", "HEAD")
	var de *DeployError
	if _, err := p.Deploy(ctx, "broken"); !errors.As(err, &de) || de.Validation == nil || de.Validation.OK {
		t.Fatalf("broken deploy: %v", err)
	}
	if gitIn(t, dir, "rev-parse", "HEAD") != head {
		t.Fatal("a broken project was committed")
	}
	edit(t, dir, "modules/output.alloy", "argument.nope.value", "argument.collector_name.value")

	// Someone else pushed: the push is rejected, never forced, and the
	// local commit is kept.
	other := filepath.Join(t.TempDir(), "other")
	gitIn(t, filepath.Dir(other), "clone", "-q", "-b", "demo", remote, other)
	write(t, other, "README", "other\n")
	gitIn(t, other, "add", "README")
	gitIn(t, other, "commit", "-q", "-m", "other")
	gitIn(t, other, "push", "-q", "origin", "demo")
	theirs := gitIn(t, remote, "rev-parse", "refs/heads/demo")
	edit(t, dir, "modules/output.alloy", "declare \"output\" {", "// mine\ndeclare \"output\" {")
	_, err = p.Deploy(ctx, "mine")
	if !errors.As(err, &de) || de.Committed == nil || !strings.Contains(de.Msg, "rejected") {
		t.Fatalf("diverged deploy: %v", err)
	}
	if gitIn(t, remote, "rev-parse", "refs/heads/demo") != theirs {
		t.Fatal("the remote branch was overwritten")
	}

	// Another branch checked out: refused.
	gitIn(t, dir, "checkout", "-q", "-b", "feature")
	st, _ = p.GitStatus(ctx)
	if st.Problem == "" {
		t.Fatal("expected a problem on another branch")
	}
	if _, err := p.Deploy(ctx, "x"); err == nil {
		t.Fatal("deploy from another branch should fail")
	}
}

func TestGitStatusNoRepo(t *testing.T) {
	needTool(t, "git")
	p, _ := NewProject(t.TempDir())
	st, err := p.GitStatus(context.Background())
	if err != nil || st.Repo || st.Problem == "" {
		t.Fatalf("%+v %v", st, err)
	}
}

func TestGitStatusIgnored(t *testing.T) {
	needTool(t, "git")
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	outer := t.TempDir()
	gitIn(t, outer, "init", "-q")
	write(t, outer, ".gitignore", "work/\n")
	os.Mkdir(filepath.Join(outer, "work"), 0o755)
	p, _ := NewProject(filepath.Join(outer, "work"))
	st, err := p.GitStatus(context.Background())
	if err != nil || st.Repo {
		t.Fatalf("ignored folder counted as a repo: %+v %v", st, err)
	}
}

func TestRedactURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://user:token@github.com/a/b.git": "https://github.com/a/b.git",
		"git@github.com:a/b.git":                "git@github.com:a/b.git",
		"/tmp/x.git":                            "/tmp/x.git",
	} {
		if got := redactURL(in); got != want {
			t.Errorf("redactURL(%q) = %q", in, got)
		}
	}
}
