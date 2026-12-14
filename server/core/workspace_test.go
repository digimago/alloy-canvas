package core

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestWorkspaceProjects(t *testing.T) {
	root := t.TempDir()
	mkRepo := func(rel string, files map[string]string) {
		dir := filepath.Join(root, rel)
		os.MkdirAll(filepath.Join(dir, ".git"), 0o755) // enough for detection
		for f, text := range files {
			os.MkdirAll(filepath.Dir(filepath.Join(dir, f)), 0o755)
			write(t, dir, f, text)
		}
	}
	mkRepo("infra", map[string]string{"modules/a.alloy": ""})
	mkRepo("team/edge", map[string]string{"edge.alloy": ""})
	mkRepo("notes", map[string]string{"README.md": "x"})                    // no Alloy: not a project
	mkRepo("infra/vendor/nested", map[string]string{"x.alloy": ""})         // inside a project: not searched
	mkRepo("settings-only", map[string]string{ConfigFile: `{"deploy":{}}`}) // project settings count
	mkRepo(".hidden", map[string]string{"h.alloy": ""})                     // dot folders are skipped
	mkRepo("a/b/c/d/deep", map[string]string{"deep.alloy": ""})             // deeper than maxProjectDepth
	ws, err := NewWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	list, err := ws.Projects()
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, p := range list {
		ids = append(ids, p.ID)
	}
	if want := []string{"infra", "settings-only", "team/edge"}; !slices.Equal(ids, want) {
		t.Fatalf("projects %v, want %v", ids, want)
	}

	p, err := ws.Project("team/edge")
	if err != nil || p.Name != "team/edge" || !strings.HasSuffix(p.Root, filepath.Join("team", "edge")) {
		t.Fatalf("project: %+v %v", p, err)
	}
	if again, _ := ws.Project("team/./edge"); again != p {
		t.Error("the same project should be returned once opened")
	}
	for _, id := range []string{"", "notes", "../x", "infra/modules"} {
		if _, err := ws.Project(id); !errors.Is(err, ErrNoProject) {
			t.Errorf("Project(%q): %v, want ErrNoProject", id, err)
		}
	}

	// A folder without repositories is itself the only project; so is a repository.
	plain := t.TempDir()
	write(t, plain, "a.alloy", "")
	for _, dir := range []string{plain, filepath.Join(root, "infra")} {
		ws, _ := NewWorkspace(dir)
		list, _ := ws.Projects()
		if len(list) != 1 || list[0].ID != "." {
			t.Errorf("%s: %+v", dir, list)
		}
		if _, err := ws.Project(""); err != nil {
			t.Errorf("%s: default project: %v", dir, err)
		}
	}

	// Read-only workspaces give read-only projects.
	ws.ReadOnly = true
	ro, _ := ws.Project("infra")
	if !ro.ReadOnly {
		t.Error("project of a read-only workspace is writable")
	}
}

func TestCreate(t *testing.T) {
	dir := t.TempDir()
	p, _ := NewProject(dir)
	for _, c := range []struct {
		in     string
		folder bool
		want   string
	}{
		{"pipeline", false, "pipeline.alloy"},
		{"modules/new/parse.alloy", false, "modules/new/parse.alloy"},
		{"/modules//more/", true, "modules/more"},
	} {
		got, err := p.Create(c.in, c.folder)
		if err != nil || got != c.want {
			t.Errorf("Create(%q): %q %v, want %q", c.in, got, err, c.want)
			continue
		}
		st, err := os.Stat(filepath.Join(dir, got))
		if err != nil || st.IsDir() != c.folder {
			t.Errorf("%s not created as expected: %v", got, err)
		}
	}
	if files, _ := p.Files(); !slices.Equal(files, []string{"modules/new/parse.alloy", "pipeline.alloy"}) {
		t.Errorf("files %v", files)
	}
	if dirs, _ := p.Dirs(); !slices.Equal(dirs, []string{"modules", "modules/more", "modules/new"}) {
		t.Errorf("dirs %v", dirs)
	}

	if _, err := p.Create("pipeline.alloy", false); !errors.Is(err, os.ErrExist) {
		t.Errorf("existing file: %v", err)
	}
	var ee *EditError
	for _, bad := range []string{"", "../out", "a/../../out", ".hidden", "-x", "sp ace", "a/.git/x"} {
		if _, err := p.Create(bad, false); !errors.As(err, &ee) {
			t.Errorf("Create(%q): %v, want a refusal", bad, err)
		}
	}
	// No symlinks out of the project.
	outside := t.TempDir()
	os.Symlink(outside, filepath.Join(dir, "link"))
	if _, err := p.Create("link/x", false); !errors.Is(err, ErrOutside) {
		t.Errorf("through a symlink: %v", err)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Error("a file was created outside the project")
	}
	p.ReadOnly = true
	if _, err := p.Create("other", false); !errors.Is(err, ErrReadOnly) {
		t.Errorf("read-only: %v", err)
	}
}

func TestLayoutDir(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "infra", ".git"), 0o755)
	write(t, filepath.Join(root, "infra"), "a.alloy", "")
	// A layout committed earlier, in the repository.
	write(t, filepath.Join(root, "infra"), "a.alloy.canvas.json", `{"version":1,"nodes":{"x":{"x":1,"y":2}}}`)
	ws, _ := NewWorkspace(root)
	ws.Name = "my work"
	ws.LayoutDir = filepath.Join(t.TempDir(), "layouts")
	p, err := ws.Project("infra")
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Layouts([]string{"a.alloy"})["a.alloy"].Nodes["x"]; got.X != 1 {
		t.Fatalf("the repository's layout is not read: %+v", got)
	}
	if err := p.SaveLayout("a.alloy", Layout{Nodes: map[string]Pos{"x": {X: 5, Y: 6}}}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "infra", "a.alloy.canvas.json")); !strings.Contains(string(b), `"x":1`) {
		t.Errorf("the repository's layout was changed: %s", b)
	}
	if _, err := os.Stat(filepath.Join(ws.LayoutDir, "my_work", "infra", "a.alloy.canvas.json")); err != nil {
		t.Errorf("layout not in the layout folder: %v", err)
	}
	if got := p.Layouts([]string{"a.alloy"})["a.alloy"].Nodes["x"]; got.X != 5 {
		t.Errorf("saved layout not read back: %+v", got)
	}
	// Clearing it keeps the old repository layout hidden.
	p.SaveLayout("a.alloy", Layout{})
	if got := p.Layouts([]string{"a.alloy"})["a.alloy"].Nodes; len(got) != 0 {
		t.Errorf("cleared layout: %+v", got)
	}
}

func TestRenameDelete(t *testing.T) {
	dir := t.TempDir()
	p, _ := NewProject(dir)
	p.LayoutDir = t.TempDir()
	write(t, dir, "a.alloy", "declare \"d\" {\n}\n")
	os.MkdirAll(filepath.Join(dir, "mods"), 0o755)
	write(t, dir, "mods/m.alloy", "")
	p.SaveLayout("a.alloy", Layout{Nodes: map[string]Pos{
		"file:a.alloy/declare.d": {X: 1}, "declare:d/loki.echo.x": {X: 2},
	}})
	p.SaveLayout("mods/m.alloy", Layout{Nodes: map[string]Pos{"file:mods/m.alloy/loki.echo.y": {X: 3}}})

	// A file moved into a folder: its layout follows, with the node IDs.
	got, err := p.Rename("a.alloy", "mods/b")
	if err != nil || got.Path != "mods/b.alloy" {
		t.Fatalf("rename: %+v %v", got, err)
	}
	l := p.Layouts([]string{"mods/b.alloy", "a.alloy"})
	if l["mods/b.alloy"].Nodes["file:mods/b.alloy/declare.d"].X != 1 || l["mods/b.alloy"].Nodes["declare:mods/d/loki.echo.x"].X != 2 {
		t.Errorf("layout not moved: %+v", l)
	}
	if _, ok := l["a.alloy"]; ok {
		t.Error("old layout left behind")
	}

	// A folder.
	if got, err := p.Rename("mods", "modules"); err != nil || got.Path != "modules" {
		t.Fatalf("rename folder: %+v %v", got, err)
	}
	if files, _ := p.Files(); !slices.Equal(files, []string{"modules/b.alloy", "modules/m.alloy"}) {
		t.Fatalf("files %v", files)
	}
	if l := p.Layouts([]string{"modules/m.alloy"}); l["modules/m.alloy"].Nodes["file:modules/m.alloy/loki.echo.y"].X != 3 {
		t.Errorf("folder layouts not moved: %+v", l)
	}

	// Refusals.
	write(t, dir, "notes.txt", "x")
	var ee *EditError
	for _, c := range [][2]string{{"notes.txt", "n.txt"}, {"modules", "modules/sub"}, {"modules/b.alloy", "../out"}} {
		if _, err := p.Rename(c[0], c[1]); !errors.As(err, &ee) {
			t.Errorf("Rename(%q, %q): %v, want a refusal", c[0], c[1], err)
		}
	}
	if _, err := p.Rename("modules/b.alloy", "modules/m"); !errors.Is(err, os.ErrExist) {
		t.Errorf("rename onto an existing file: %v", err)
	}

	// Delete a file, then a folder; a folder with other files is refused.
	if err := pDelete(p, "modules/b.alloy"); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "modules/README.md", "x")
	if err := pDelete(p, "modules"); !errors.As(err, &ee) {
		t.Errorf("folder with other files: %v", err)
	}
	os.Remove(filepath.Join(dir, "modules/README.md"))
	if err := pDelete(p, "modules"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "modules")); !errors.Is(err, os.ErrNotExist) {
		t.Error("folder not deleted")
	}
	if l := p.Layouts([]string{"modules/m.alloy"}); len(l) != 0 {
		t.Error("layout of a deleted file left behind")
	}
	if err := pDelete(p, "notes.txt"); !errors.As(err, &ee) {
		t.Errorf("deleting another file: %v", err)
	}
	p.ReadOnly = true
	if err := pDelete(p, "x.alloy"); !errors.Is(err, ErrReadOnly) {
		t.Errorf("read-only: %v", err)
	}
}

func pDelete(p *Project, rel string) error {
	_, err := p.Delete(rel, false)
	return err
}
