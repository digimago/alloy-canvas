package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// alloy-canvas.json comes with a project, possibly from someone else: it must
// not be able to run code through Check, Run sample or Deploy.
func TestConfigRefusesUnsafeValues(t *testing.T) {
	cases := map[string]string{
		`{"check":{"config":"main.alloy","env":{"LD_PRELOAD":"./x.so"}}}`:       "LD_PRELOAD",
		`{"check":{"config":"main.alloy","env":{"dyld_insert_libraries":"x"}}}`: "dyld_insert_libraries",
		`{"check":{"config":"main.alloy","env":{"PATH":"/tmp"}}}`:               "PATH",
		`{"check":{"config":"main.alloy","env":{"A=B":"x"}}}`:                   "valid variable name",
		`{"deploy":{"remote":"--receive-pack=touch /tmp/x"}}`:                   "deploy.remote",
		`{"deploy":{"remote":"https://example.com/x.git"}}`:                     "deploy.remote",
		`{"deploy":{"branch":"-f"}}`:                                            "deploy.branch",
		`{"deploy":{"branch":"a..b"}}`:                                          "deploy.branch",
		`{"deploy":{"branch":"x y"}}`:                                           "deploy.branch",
	}
	for cfg, want := range cases {
		p := configProject(t, cfg)
		_, err := p.LoadConfig()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want an error about %s", cfg, err, want)
		}
	}
	ok := `{"check":{"config":"main.alloy","env":{"LOKI_URL":"http://x","_x1":"y"}},"deploy":{"remote":"upstream","branch":"release/config-1.2"}}`
	if _, err := configProject(t, ok).LoadConfig(); err != nil {
		t.Errorf("valid config refused: %v", err)
	}
}

func configProject(t *testing.T, cfg string) *Project {
	t.Helper()
	dir := t.TempDir()
	for name, text := range map[string]string{"main.alloy": "", ConfigFile: cfg} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	p, err := NewProject(dir)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// A symlinked .alloy file is listed only when it points inside the project.
func TestFilesSkipsSymlinksOutside(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := configProject(t, "{}")
	if err := os.Symlink(outside, filepath.Join(p.Root, "leak.alloy")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("main.alloy", filepath.Join(p.Root, "alias.alloy")); err != nil {
		t.Fatal(err)
	}
	files, err := p.Files()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(files, ",") != "alias.alloy,main.alloy" {
		t.Errorf("files = %v, want alias.alloy and main.alloy only", files)
	}
}
