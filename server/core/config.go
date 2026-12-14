package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// ConfigFile holds per-project settings, at the project root. It is meant to
// be committed with the project, so it never holds secrets.
const ConfigFile = "alloy-canvas.json"

// Config is the content of alloy-canvas.json. Every field is optional.
type Config struct {
	// Stability is the minimum stability level Alloy runs with
	// (generally-available, public-preview, experimental).
	Stability string `json:"stability,omitempty"`
	// Community enables community components.
	Community bool          `json:"community,omitempty"`
	Check     *CheckConfig  `json:"check,omitempty"`
	Deploy    *DeployConfig `json:"deploy,omitempty"`
}

// CheckConfig runs a second, short-lived Alloy on the working copy, like
// loki-demo's "make check": alloy validate does not look inside imported
// modules, running them does.
type CheckConfig struct {
	// Config is the project-relative path of the config to run, which
	// imports the modules (typically with import.file).
	Config string `json:"config"`
	// Env is added to the environment; "${root}" is replaced by the
	// absolute project root. Use dummy values for credentials.
	Env map[string]string `json:"env,omitempty"`
	// Timeout is how long to wait for Alloy to be ready (default 30s).
	Timeout string `json:"timeout,omitempty"`
}

// DeployConfig says where "Deploy" pushes to.
type DeployConfig struct {
	// Branch to push to; default the checked-out branch. Deploy refuses to
	// run when another branch is checked out.
	Branch string `json:"branch,omitempty"`
	// Remote to push to; default "origin".
	Remote string `json:"remote,omitempty"`
	// CollectorURL links to the UI of an Alloy that pulls the branch.
	CollectorURL string `json:"collectorUrl,omitempty"`
}

// LoadConfig reads alloy-canvas.json; a missing file is an empty config.
func (p *Project) LoadConfig() (*Config, error) {
	b, err := os.ReadFile(filepath.Join(p.Root, ConfigFile))
	if errors.Is(err, os.ErrNotExist) {
		return &Config{}, nil
	}
	if err != nil {
		return nil, err
	}
	var c Config
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return nil, &EditError{Msg: fmt.Sprintf("%s: %v", ConfigFile, err)}
	}
	if c.Check != nil {
		if c.Check.Config == "" {
			return nil, &EditError{Msg: ConfigFile + ": check.config is required"}
		}
		if _, err := p.abs(c.Check.Config); err != nil {
			return nil, &EditError{Msg: ConfigFile + ": check.config: " + err.Error()}
		}
		for k := range c.Check.Env {
			if err := checkEnvName(k); err != nil {
				return nil, &EditError{Msg: ConfigFile + ": check.env: " + err.Error()}
			}
		}
		if c.Check.Timeout != "" {
			if _, err := time.ParseDuration(c.Check.Timeout); err != nil {
				return nil, &EditError{Msg: ConfigFile + ": check.timeout: " + err.Error()}
			}
		}
	}
	if c.Deploy != nil {
		if r := c.Deploy.Remote; r != "" && !remoteNameRe.MatchString(r) {
			return nil, &EditError{Msg: ConfigFile + ": deploy.remote must be the name of a git remote (like origin), not a URL or option"}
		}
		if b := c.Deploy.Branch; b != "" && !branchNameOK(b) {
			return nil, &EditError{Msg: ConfigFile + ": deploy.branch is not a valid branch name"}
		}
	}
	if c.Deploy != nil && c.Deploy.CollectorURL != "" &&
		!strings.HasPrefix(c.Deploy.CollectorURL, "http://") && !strings.HasPrefix(c.Deploy.CollectorURL, "https://") {
		return nil, &EditError{Msg: ConfigFile + ": deploy.collectorUrl must be an http(s) URL"}
	}
	return &c, nil
}

var (
	envNameRe    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	remoteNameRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*$`)
)

// checkEnvName refuses variables that change how a program is loaded:
// alloy-canvas.json comes with the project, and a project from elsewhere
// must not be able to run code of its own through Check or Run sample.
func checkEnvName(k string) error {
	if !envNameRe.MatchString(k) {
		return fmt.Errorf("%q is not a valid variable name", k)
	}
	u := strings.ToUpper(k)
	for _, bad := range []string{"LD_", "DYLD_"} {
		if strings.HasPrefix(u, bad) {
			return fmt.Errorf("%s is not allowed: it changes how programs are loaded", k)
		}
	}
	switch u {
	case "GCONV_PATH", "LOCPATH", "PATH", "HOME", "GIT_SSH_COMMAND":
		return fmt.Errorf("%s is not allowed", k)
	}
	return nil
}

// branchNameOK is a short form of git check-ref-format --branch.
func branchNameOK(b string) bool {
	if b == "" || strings.HasPrefix(b, "-") || strings.HasPrefix(b, "/") || strings.HasSuffix(b, "/") ||
		strings.HasSuffix(b, ".") || strings.HasSuffix(b, ".lock") || strings.Contains(b, "..") ||
		strings.Contains(b, "//") || strings.Contains(b, "@{") || b == "@" {
		return false
	}
	for _, r := range b {
		if r <= ' ' || r == 0x7f || strings.ContainsRune("~^:?*[\\", r) {
			return false
		}
	}
	for _, part := range strings.Split(b, "/") {
		if strings.HasPrefix(part, ".") {
			return false
		}
	}
	return true
}

// alloyFlags are the flags shared by alloy validate and alloy run.
func (c *Config) alloyFlags() []string {
	var out []string
	if c.Stability != "" {
		out = append(out, "--stability.level="+c.Stability)
	}
	if c.Community {
		out = append(out, "--feature.community-components.enabled")
	}
	return out
}
