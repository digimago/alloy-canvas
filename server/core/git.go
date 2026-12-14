package core

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Deploy rules: commit only the project's own files, push
// to a branch with an explicit refs/heads/ refspec, never force, never push
// or create tags (a tag named like the tracked branch breaks import.git), and
// never wait for a password prompt.

// ErrNoRepo means the project is not inside a git working copy.
var ErrNoRepo = errors.New("the project is not in a git repository")

// GitStatus is what the Deploy dialog shows.
type GitStatus struct {
	Repo         bool         `json:"repo"`
	Branch       string       `json:"branch,omitempty"` // checked out; "" when detached
	Target       string       `json:"target,omitempty"` // branch Deploy pushes to
	Remote       string       `json:"remote,omitempty"`
	RemoteURL    string       `json:"remoteUrl,omitempty"` // without credentials
	Ahead        int          `json:"ahead"`               // commits not on the remote branch (as last fetched)
	Head         *Commit      `json:"head,omitempty"`
	Changes      []FileChange `json:"changes"`
	CollectorURL string       `json:"collectorUrl,omitempty"`
	// Problem says why Deploy cannot run, if it cannot.
	Problem string `json:"problem,omitempty"`
}

// Commit is a commit summary.
type Commit struct {
	Hash    string `json:"hash"`
	Short   string `json:"short"`
	Subject string `json:"subject"`
	Date    string `json:"date"`
}

// FileChange is a changed file of the project, with both versions.
type FileChange struct {
	Path   string `json:"path"`   // project-relative
	Status string `json:"status"` // modified, added, deleted
	// Deployable files are committed by Deploy: .alloy files, their
	// .canvas.json layouts and alloy-canvas.json. Others are left alone.
	Deployable bool   `json:"deployable"`
	Before     string `json:"before"` // at HEAD
	After      string `json:"after"`  // on disk
}

// DeployResult reports what Deploy did.
type DeployResult struct {
	Commit       *Commit     `json:"commit,omitempty"` // nil when there was nothing to commit
	Pushed       bool        `json:"pushed"`
	Branch       string      `json:"branch"`
	Remote       string      `json:"remote"`
	CollectorURL string      `json:"collectorUrl,omitempty"`
	Validation   *Validation `json:"validation"`
}

// DeployError is a deploy that stopped; Committed says whether a local commit
// was made (then only the push failed).
type DeployError struct {
	Msg        string
	Committed  *Commit
	Validation *Validation
}

func (e *DeployError) Error() string { return e.Msg }

func deployable(rel string) bool {
	return strings.HasSuffix(rel, ".alloy") || rel == ConfigFile
}

// git runs git in the project root without prompts.
func (p *Project) git(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = p.Root
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=", "SSH_ASKPASS=")
	if os.Getenv("GIT_SSH_COMMAND") == "" {
		cmd.Env = append(cmd.Env, "GIT_SSH_COMMAND=ssh -o BatchMode=yes")
	}
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return out.String(), fmt.Errorf("git %s: %s", args[0], msg)
	}
	return out.String(), nil
}

type repoInfo struct {
	prefix string // the project root inside the repo, "" or "dir/"
	branch string
}

func (p *Project) repo(ctx context.Context) (*repoInfo, error) {
	out, err := p.git(ctx, "rev-parse", "--is-inside-work-tree", "--show-prefix")
	if err != nil || !strings.HasPrefix(out, "true") {
		return nil, ErrNoRepo
	}
	// A project inside a repository that ignores it cannot be committed.
	if _, err := p.git(ctx, "check-ignore", "-q", "."); err == nil {
		return nil, ErrNoRepo
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	ri := &repoInfo{}
	if len(lines) > 1 {
		ri.prefix = lines[1]
	}
	if b, err := p.git(ctx, "symbolic-ref", "--quiet", "--short", "HEAD"); err == nil {
		ri.branch = strings.TrimSpace(b)
	}
	return ri, nil
}

func (p *Project) head(ctx context.Context) *Commit {
	out, err := p.git(ctx, "log", "-1", "--format=%H%x00%h%x00%s%x00%cI")
	if err != nil {
		return nil
	}
	f := strings.SplitN(strings.TrimRight(out, "\n"), "\x00", 4)
	if len(f) < 4 {
		return nil
	}
	return &Commit{Hash: f[0], Short: f[1], Subject: f[2], Date: f[3]}
}

// redactURL drops credentials from a remote URL.
func redactURL(u string) string {
	if pu, err := url.Parse(u); err == nil && pu.User != nil && pu.Scheme != "" {
		pu.User = nil
		return pu.String()
	}
	return u
}

// GitStatus reports the branch and the changed files under the project root.
func (p *Project) GitStatus(ctx context.Context) (*GitStatus, error) {
	st := &GitStatus{Changes: []FileChange{}}
	cfg, err := p.LoadConfig()
	if err != nil {
		return nil, err
	}
	ri, err := p.repo(ctx)
	if errors.Is(err, ErrNoRepo) {
		st.Problem = "The project folder is not in a git repository (or the repository ignores it)."
		return st, nil
	}
	if err != nil {
		return nil, err
	}
	st.Repo = true
	st.Branch = ri.branch
	st.Remote = "origin"
	if cfg.Deploy != nil {
		if cfg.Deploy.Remote != "" {
			st.Remote = cfg.Deploy.Remote
		}
		st.Target = cfg.Deploy.Branch
		st.CollectorURL = cfg.Deploy.CollectorURL
	}
	if st.Target == "" {
		st.Target = ri.branch
	}
	if u, err := p.git(ctx, "remote", "get-url", st.Remote); err == nil {
		st.RemoteURL = redactURL(strings.TrimSpace(u))
	}
	st.Head = p.head(ctx)
	switch {
	case ri.branch == "":
		st.Problem = "No branch is checked out (detached HEAD)."
	case st.Target != ri.branch:
		st.Problem = fmt.Sprintf("Deploy pushes to %q, but %q is checked out.", st.Target, ri.branch)
	case st.RemoteURL == "":
		st.Problem = fmt.Sprintf("There is no remote %q.", st.Remote)
	}
	if st.Head != nil && st.RemoteURL != "" {
		if out, err := p.git(ctx, "rev-list", "--count", st.Remote+"/"+st.Target+"..HEAD"); err == nil {
			st.Ahead, _ = strconv.Atoi(strings.TrimSpace(out))
		} else {
			st.Ahead = -1 // the remote branch is not known yet (never fetched or new)
		}
	}

	changes, err := p.changes(ctx, ri)
	if err != nil {
		return nil, err
	}
	st.Changes = changes
	return st, nil
}

// changes lists changed files under the project root against HEAD, with
// their old and new text.
func (p *Project) changes(ctx context.Context, ri *repoInfo) ([]FileChange, error) {
	out, err := p.git(ctx, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--no-renames", "--", ".")
	if err != nil {
		return nil, err
	}
	list := []FileChange{}
	for _, rec := range strings.Split(out, "\x00") {
		if len(rec) < 4 {
			continue
		}
		code, repoPath := rec[:2], rec[3:]
		rel, ok := strings.CutPrefix(repoPath, ri.prefix)
		if !ok {
			continue
		}
		if strings.HasSuffix(rel, ".canvas.json") {
			continue // canvas positions are not part of the configuration
		}
		fc := FileChange{Path: rel, Status: "modified", Deployable: deployable(rel)}
		switch {
		case code == "??" || strings.Contains(code, "A"):
			fc.Status = "added"
		case strings.Contains(code, "D"):
			fc.Status = "deleted"
		}
		if fc.Deployable {
			if fc.Status != "added" {
				before, err := p.git(ctx, "show", "HEAD:"+repoPath)
				if err == nil {
					fc.Before = before
				}
			}
			if fc.Status != "deleted" {
				if b, err := os.ReadFile(filepath.Join(p.Root, filepath.FromSlash(rel))); err == nil {
					fc.After = string(b)
				}
			}
			if fc.Before == fc.After && fc.Status == "modified" {
				continue // mode-only or line-ending change
			}
		}
		list = append(list, fc)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Path < list[j].Path })
	return list, nil
}

var commitMsgRe = regexp.MustCompile(`\S`)

// Deploy validates the project, commits its changed files and pushes them.
func (p *Project) Deploy(ctx context.Context, message string) (*DeployResult, error) {
	if p.ReadOnly {
		return nil, ErrReadOnly
	}
	if !commitMsgRe.MatchString(message) {
		return nil, &EditError{Msg: "a commit message is required"}
	}
	p.mu.Lock()
	defer p.mu.Unlock()

	st, err := p.GitStatus(ctx)
	if err != nil {
		return nil, err
	}
	if st.Problem != "" {
		return nil, &DeployError{Msg: st.Problem}
	}
	v, err := p.Validate(ctx)
	if err != nil {
		return nil, err
	}
	if !v.OK {
		return nil, &DeployError{Msg: "the project does not validate; fix the errors first", Validation: v}
	}
	res := &DeployResult{Branch: st.Target, Remote: st.Remote, CollectorURL: st.CollectorURL, Validation: v}

	var paths []string
	for _, c := range st.Changes {
		if c.Deployable {
			paths = append(paths, c.Path)
		}
	}
	if len(paths) > 0 {
		add := append([]string{"add", "-A", "--"}, paths...)
		if _, err := p.git(ctx, add...); err != nil {
			return nil, err
		}
		// --only commits these paths, whatever else may be staged.
		commit := append([]string{"commit", "--only", "-m", message, "--"}, paths...)
		if _, err := p.git(ctx, commit...); err != nil {
			return nil, &DeployError{Msg: err.Error()}
		}
		res.Commit = p.head(ctx)
	} else if st.Ahead == 0 {
		return nil, &EditError{Msg: "nothing to deploy: no changes and nothing waiting to be pushed"}
	}

	// Explicit refs/heads/ so a tag of the same name is never involved; no
	// --force, no --tags, no --follow-tags.
	// "--": the remote and branch come from alloy-canvas.json and are never options.
	if _, err := p.git(ctx, "push", "--no-follow-tags", "--porcelain", "--", st.Remote, "HEAD:refs/heads/"+st.Target); err != nil {
		msg := err.Error()
		if strings.Contains(msg, "rejected") || strings.Contains(msg, "non-fast-forward") || strings.Contains(msg, "fetch first") {
			msg = fmt.Sprintf("The push was rejected: %s/%s has commits that are not here. Pull them in first (alloy-canvas never force-pushes). Your commit is kept locally.", st.Remote, st.Target)
		}
		return nil, &DeployError{Msg: msg, Committed: res.Commit, Validation: v}
	}
	res.Pushed = true
	return res, nil
}
