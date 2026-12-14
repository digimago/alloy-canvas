package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeleteReferences(t *testing.T) {
	dir := t.TempDir()
	p, _ := NewProject(dir)
	p.LayoutDir = t.TempDir()
	os.MkdirAll(filepath.Join(dir, "modules"), 0o755)
	write(t, dir, "modules/pipe.alloy", `declare "pipe" {
  argument "forward_to" { }
  export "receiver" {
    value = loki.process.p.receiver
  }
  loki.process "p" {
    forward_to = argument.forward_to.value
  }
}
`)
	write(t, dir, "modules/keep.alloy", "declare \"keep\" {\n}\n")
	write(t, dir, "main.alloy", `import.file "mods" {
  filename = "modules"
}

import.file "one" {
  filename = "modules/pipe.alloy"
}

loki.source.file "logs" {
  targets    = []
  forward_to = [mods.pipe.default.receiver, loki.write.out.receiver]
}

mods.pipe "default" {
  forward_to = [loki.write.out.receiver]
}

mods.keep "k" { }

loki.write "out" {
  endpoint {
    url = "http://loki"
  }
}
`)
	refs, err := p.DeleteReferences("modules/pipe.alloy")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, r := range refs {
		names = append(names, r.Name)
	}
	// The folder import stays (keep.alloy is still in it); the file import goes.
	if got := strings.Join(names, ", "); got != `mods.pipe "default", import.file "one"` {
		t.Fatalf("references: %s", got)
	}
	if _, err := p.Delete("modules/pipe.alloy", true); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "main.alloy"))
	m := string(b)
	for _, gone := range []string{`mods.pipe "default"`, `import.file "one"`, "mods.pipe.default.receiver"} {
		if strings.Contains(m, gone) {
			t.Errorf("%s left in:\n%s", gone, m)
		}
	}
	for _, kept := range []string{`import.file "mods"`, `mods.keep "k"`, "forward_to = [loki.write.out.receiver]"} {
		if !strings.Contains(m, kept) {
			t.Errorf("%s removed from:\n%s", kept, m)
		}
	}
	if mod, _ := p.Open("main.alloy"); len(mod.Problems) != 0 {
		t.Errorf("problems after delete: %+v", mod.Problems)
	}
}
