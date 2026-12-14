package core

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// Workspace is the folder the server was started on. It holds one or more
// projects: every git working copy under it with Alloy files, or the folder
// itself when it is a working copy or holds no working copies.
type Workspace struct {
	Root     string // absolute, symlinks resolved
	Name     string // name of the project at the root, if any
	ReadOnly bool
	Alloy    string
	// LayoutDir is the folder for canvas positions, outside the projects;
	// each project gets a subfolder. Empty: positions are kept in the projects.
	LayoutDir string

	mu       sync.Mutex
	projects map[string]*Project
}

// ProjectInfo describes a project in the picker.
type ProjectInfo struct {
	ID   string `json:"id"`   // path relative to the workspace root; "." for the root
	Name string `json:"name"` // shown in the picker
	Git  bool   `json:"git"`
}

// ErrNoProject is returned for a project ID that is not in the workspace.
var ErrNoProject = errors.New("no such project in the workspace")

// maxProjectDepth limits how deep the workspace is searched for repositories.
const maxProjectDepth = 4

// NewWorkspace opens the folder dir.
func NewWorkspace(dir string) (*Workspace, error) {
	p, err := NewProject(dir) // checks that dir is a directory
	if err != nil {
		return nil, err
	}
	return &Workspace{Root: p.Root, Name: p.Name, Alloy: "alloy", projects: map[string]*Project{}}, nil
}

func isRepo(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

// Projects lists the projects, sorted by ID; the root comes first.
func (w *Workspace) Projects() ([]ProjectInfo, error) {
	if isRepo(w.Root) {
		return []ProjectInfo{{ID: ".", Name: w.Name, Git: true}}, nil
	}
	var out []ProjectInfo
	err := filepath.WalkDir(w.Root, func(full string, d fs.DirEntry, err error) error {
		if err != nil {
			if full == w.Root {
				return err
			}
			return nil // unreadable folders are skipped
		}
		if !d.IsDir() || full == w.Root {
			return nil
		}
		if skipDir(d.Name()) {
			return filepath.SkipDir
		}
		rel, _ := filepath.Rel(w.Root, full)
		rel = filepath.ToSlash(rel)
		if isRepo(full) {
			if hasAlloy(full) {
				out = append(out, ProjectInfo{ID: rel, Name: rel, Git: true})
			}
			return filepath.SkipDir // a repository is one project; nested ones are not searched
		}
		if strings.Count(rel, "/")+1 >= maxProjectDepth {
			return filepath.SkipDir
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		// No repositories: the folder itself is the project (deploying is then unavailable).
		return []ProjectInfo{{ID: ".", Name: w.Name}}, nil
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// hasAlloy reports whether a folder holds an .alloy file or project settings.
func hasAlloy(dir string) bool {
	if _, err := os.Stat(filepath.Join(dir, ConfigFile)); err == nil {
		return true
	}
	found := errors.New("found")
	err := filepath.WalkDir(dir, func(full string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && full != dir && skipDir(d.Name()) {
			return filepath.SkipDir
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".alloy") {
			return found
		}
		return nil
	})
	return err == found
}

// Project returns the project with the given ID. An empty ID means the only
// project, if there is just one.
func (w *Workspace) Project(id string) (*Project, error) {
	list, err := w.Projects()
	if err != nil {
		return nil, err
	}
	if id == "" {
		if len(list) != 1 {
			return nil, ErrNoProject
		}
		id = list[0].ID
	}
	id = path.Clean(id)
	var info *ProjectInfo
	for i := range list {
		if list[i].ID == id {
			info = &list[i]
		}
	}
	if info == nil {
		return nil, ErrNoProject
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if p := w.projects[id]; p != nil {
		return p, nil
	}
	p, err := NewProject(filepath.Join(w.Root, filepath.FromSlash(id)))
	if err != nil {
		return nil, err
	}
	if p.Root != w.Root && !strings.HasPrefix(p.Root, w.Root+string(filepath.Separator)) {
		return nil, ErrOutside // a symlink out of the workspace
	}
	p.Name = info.Name
	p.Alloy = w.Alloy
	if w.LayoutDir != "" {
		key := w.Name
		if id != "." {
			key += "/" + id
		}
		p.LayoutDir = filepath.Join(w.LayoutDir, filepath.FromSlash(safeKey(key)))
	}
	if w.ReadOnly {
		p.ReadOnly = true
	} else {
		p.CheckWritable()
	}
	w.projects[id] = p
	return p, nil
}

var unsafeKey = regexp.MustCompile(`[^A-Za-z0-9._/-]+`)

// safeKey turns a project's name into a relative folder name.
func safeKey(k string) string {
	k = unsafeKey.ReplaceAllString(k, "_")
	parts := []string{}
	for _, p := range strings.Split(k, "/") {
		if p != "" && p != "." && p != ".." {
			parts = append(parts, p)
		}
	}
	if len(parts) == 0 {
		return "_"
	}
	return strings.Join(parts, "/")
}
