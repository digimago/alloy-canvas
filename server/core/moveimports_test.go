package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenameUpdatesImports(t *testing.T) {
	dir := t.TempDir()
	p, _ := NewProject(dir)
	p.LayoutDir = t.TempDir()
	put := func(rel, text string) {
		t.Helper()
		os.MkdirAll(filepath.Join(dir, filepath.Dir(rel)), 0o755)
		write(t, dir, rel, text)
	}
	read := func(rel string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, rel))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	put("modules/pipeline.alloy", "declare \"pipe\" {\n}\n")
	put("modules/extra.alloy", "declare \"extra\" {\n}\n")
	put("other/o.alloy", "declare \"o\" {\n}\n")
	put(ConfigFile, `{"check": {"config": "main.alloy", "env": {"PIPE": "${root}/modules/pipeline.alloy", "BASE": "${root}", "TAIL": "/modules/extra.alloy"}}}`)
	put("main.alloy", `import.file "mods" {
  filename = "modules"
}

import.file "pipe" {
  filename = file.path_join(module_path, "modules", "pipeline.alloy")
}

import.file "fromenv" {
  filename = sys.env("PIPE")
}

import.file "split" {
  filename = sys.env("BASE") + sys.env("TAIL")
}

import.file "other" {
  filename = "other"
}

declare "inner" {
  import.git "g" {
    repository = "https://example.com/repo.git"
    path       = "modules/extra.alloy"
  }
}
`)
	put("infra/main.alloy", "import.file \"m\" {\n  filename = \"../modules\"\n}\n")

	// A file in the folder: the path_join piece changes, and so does the
	// check.env value the env-based import uses.
	r, err := p.Rename("modules/pipeline.alloy", "modules/pipe.alloy")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Imports) != 2 || r.Imports[0].Label != "check.env PIPE" || r.Imports[0].Target != "modules/pipe.alloy" || r.Imports[1].To != `"pipe.alloy"` || len(r.NotUpdated) != 0 {
		t.Fatalf("file rename: %+v", r)
	}
	if c := read(ConfigFile); !strings.Contains(c, `"${root}/modules/pipe.alloy"`) {
		t.Errorf("check.env not updated: %s", c)
	}
	if m := read("main.alloy"); !strings.Contains(m, `file.path_join(module_path, "modules", "pipe.alloy")`) {
		t.Errorf("path_join not updated:\n%s", m)
	}

	// The folder: every import of it or into it follows, the rest stays.
	r, err = p.Rename("modules", "lib/mods")
	if err != nil {
		t.Fatal(err)
	}
	m := read("main.alloy")
	for _, want := range []string{
		`filename = "lib/mods"`,
		`file.path_join(module_path, "lib/mods", "pipe.alloy")`,
		`path       = "lib/mods/extra.alloy"`,
		`filename = "other"`,
	} {
		if !strings.Contains(m, want) {
			t.Errorf("main.alloy lacks %s:\n%s", want, m)
		}
	}
	if got := read("infra/main.alloy"); !strings.Contains(got, `"../lib/mods"`) {
		t.Errorf("relative import not updated:\n%s", got)
	}
	if len(r.Imports) != 5 { // check.env PIPE and four imports
		t.Errorf("fixes: %+v", r.Imports)
	}
	// An env-based path that is not one ${root} value cannot be changed here.
	if len(r.NotUpdated) != 1 || !strings.Contains(r.NotUpdated[0].Label, "split") || !strings.Contains(r.NotUpdated[0].Reason, "sys.env") {
		t.Errorf("not updated: %+v", r.NotUpdated)
	}

	// The importing file moves deeper: its relative path is redone.
	if _, err := p.Rename("infra/main.alloy", "infra/deep/main.alloy"); err != nil {
		t.Fatal(err)
	}
	if got := read("infra/deep/main.alloy"); !strings.Contains(got, `"../../lib/mods"`) {
		t.Errorf("moved importer not updated:\n%s", got)
	}

	// Renaming the check config updates check.config.
	if _, err := p.Rename("main.alloy", "top.alloy"); err != nil {
		t.Fatal(err)
	}
	if c := read(ConfigFile); !strings.Contains(c, `"config": "top.alloy"`) {
		t.Errorf("check.config not updated: %s", c)
	}

	// Every import still resolves.
	mod, err := p.Open(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, imp := range mod.Imports {
		if imp.Target == "" && imp.Label != "split" {
			t.Errorf("import %s no longer resolves: %s", imp.Label, imp.Note)
		}
	}
}

func TestReplaceSegment(t *testing.T) {
	for _, c := range [][4]string{
		{"modules", "modules", "lib", "lib"},
		{"/x/modules/a.alloy", "modules", "lib", "/x/lib/a.alloy"},
		{"mymodules/modules", "modules", "lib", "mymodules/lib"},
		{"a/b", "b", "", "a"},
		{"b/c", "b", "", "c"},
	} {
		got, ok := replaceSegment(c[0], c[1], c[2])
		if !ok || got != c[3] {
			t.Errorf("replaceSegment(%q, %q, %q) = %q, want %q", c[0], c[1], c[2], got, c[3])
		}
	}
	if _, ok := replaceSegment("mymodules", "modules", "lib"); ok {
		t.Error("replaced part of a segment")
	}
}
