package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// Project is a directory on disk the editor works in. All paths given to and
// returned by it are slash-separated and relative to Root.
type Project struct {
	Root string // absolute, symlinks resolved
	Name string // shown in the UI; defaults to the root's directory name
	// ReadOnly refuses all writes (set by CheckWritable or the -readonly flag).
	ReadOnly bool
	// Alloy is the alloy binary used for validation; "alloy" on PATH by default.
	Alloy string
	// LayoutDir keeps the canvas positions outside the repository, so they
	// never show up in a diff or a commit. Empty: next to the files, as
	// <file>.canvas.json (used by tests and for read-only viewing).
	LayoutDir string

	mu sync.Mutex // serialises writes and deploys
}

// ErrOutside is returned for paths that escape the project root.
var ErrOutside = errors.New("path is outside the project")

// NewProject opens a project at dir.
func NewProject(dir string) (*Project, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(real)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", dir)
	}
	return &Project{Root: real, Name: filepath.Base(real), Alloy: "alloy"}, nil
}

// abs maps a project-relative path to an absolute one inside the root.
func (p *Project) abs(rel string) (string, error) {
	rel = path.Clean("/" + filepath.ToSlash(rel))[1:]
	full := filepath.Join(p.Root, filepath.FromSlash(rel))
	real, err := filepath.EvalSymlinks(full)
	if err != nil {
		return "", err
	}
	if real != p.Root && !strings.HasPrefix(real, p.Root+string(filepath.Separator)) {
		return "", ErrOutside
	}
	return real, nil
}

func skipDir(name string) bool {
	return strings.HasPrefix(name, ".") || name == "node_modules"
}

// Files lists every .alloy file in the project.
func (p *Project) Files() ([]string, error) {
	var out []string
	err := filepath.WalkDir(p.Root, func(full string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if full != p.Root && skipDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), ".alloy") {
			rel, _ := filepath.Rel(p.Root, full)
			// A symlink is followed only when it stays inside the project:
			// a project must not show files from elsewhere on this machine.
			if d.Type()&fs.ModeSymlink != 0 {
				if _, err := p.abs(filepath.ToSlash(rel)); err != nil {
					return nil
				}
			}
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(out)
	if out == nil {
		out = []string{}
	}
	return out, err
}

// Open builds the model for a file or a directory (recursively). Sibling
// files of every shown file are read too, for their declares.
func (p *Project) Open(rel string) (*Model, error) {
	relClean, show, err := p.shown(rel)
	if err != nil {
		return nil, err
	}
	// Every file is read: imports may load modules from anywhere in the project.
	files, err := p.readAll()
	if err != nil {
		return nil, err
	}
	m := AnalyzeWith(files, show, relClean, p.analyzeOptions())
	m.Layouts = p.Layouts(show)
	m.ReadOnly = p.ReadOnly
	return m, nil
}

// Expand builds the read-only model of the pipeline as Alloy runs it: the
// opened file(s) with every module instance opened up in place (see expand.go).
func (p *Project) Expand(rel string) (*Model, error) {
	relClean, show, err := p.shown(rel)
	if err != nil {
		return nil, err
	}
	files, err := p.readAll()
	if err != nil {
		return nil, err
	}
	full := AnalyzeWith(files, sortedKeys(files), relClean, p.analyzeOptions())
	return expandModel(full, show), nil
}

// shown is the cleaned path of a file or folder and the .alloy files it shows.
func (p *Project) shown(rel string) (string, []string, error) {
	full, err := p.abs(rel)
	if err != nil {
		return "", nil, err
	}
	st, err := os.Stat(full)
	if err != nil {
		return "", nil, err
	}
	relClean, _ := filepath.Rel(p.Root, full)
	relClean = filepath.ToSlash(relClean)
	if !st.IsDir() {
		if !strings.HasSuffix(full, ".alloy") {
			return "", nil, fmt.Errorf("%s is not an .alloy file", rel)
		}
		return relClean, []string{relClean}, nil
	}
	all, err := p.Files()
	if err != nil {
		return "", nil, err
	}
	var show []string
	for _, f := range all {
		if relClean == "." || strings.HasPrefix(f, relClean+"/") {
			show = append(show, f)
		}
	}
	return relClean, show, nil
}

// analyzeOptions are the settings import paths are worked out with.
func (p *Project) analyzeOptions() Options {
	opts := Options{Root: p.Root}
	if cfg, err := p.LoadConfig(); err == nil {
		p.addEnv(&opts, cfg)
	}
	return opts
}

// optionsFrom is analyzeOptions for a config text not yet on disk.
func (p *Project) optionsFrom(text []byte) Options {
	opts := Options{Root: p.Root}
	var cfg Config
	if json.Unmarshal(text, &cfg) == nil {
		p.addEnv(&opts, &cfg)
	}
	return opts
}

func (p *Project) addEnv(opts *Options, cfg *Config) {
	if cfg.Check == nil {
		return
	}
	opts.Env = map[string]string{}
	for k, v := range cfg.Check.Env {
		opts.Env[k] = strings.ReplaceAll(v, "${root}", p.Root)
	}
}

// moveConfigPaths rewrites the paths in alloy-canvas.json that point at what
// moved: check.config, and check.env values under ${root} or the project's
// absolute path. It edits the JSON text so its layout stays. It returns nil
// when nothing changes.
func (p *Project) moveConfigPaths(from, to string) ([]byte, []ImportFix, error) {
	text, err := os.ReadFile(filepath.Join(p.Root, ConfigFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	cfg, err := p.LoadConfig()
	if err != nil || cfg.Check == nil {
		return nil, nil, nil // a broken config is reported by Check, not here
	}
	var fixes []ImportFix
	swap := func(label, old, repl, target string) {
		if old == repl {
			return
		}
		qo, _ := json.Marshal(old)
		qn, _ := json.Marshal(repl)
		if !bytes.Contains(text, qo) {
			return
		}
		text = bytes.ReplaceAll(text, qo, qn)
		fixes = append(fixes, ImportFix{File: ConfigFile, Label: label, Target: target, From: string(qo), To: string(qn)})
	}
	nc := movePath(cleanRel(cfg.Check.Config), from, to)
	swap("check.config", cfg.Check.Config, nc, nc)
	for _, k := range sortedKeys(cfg.Check.Env) {
		v := cfg.Check.Env[k]
		for _, prefix := range []string{"${root}/", p.Root + "/"} {
			if rest, ok := strings.CutPrefix(v, prefix); ok {
				trail := ""
				if strings.HasSuffix(rest, "/") {
					trail = "/"
				}
				nr := movePath(cleanRel(rest), from, to)
				swap("check.env "+k, v, prefix+nr+trail, nr)
				break
			}
		}
	}
	if fixes == nil {
		return nil, nil, nil
	}
	return text, fixes, nil
}

// Dirs lists every folder in the project (not the root itself), so that
// folders without .alloy files show in the file tree too.
func (p *Project) Dirs() ([]string, error) {
	out := []string{}
	err := filepath.WalkDir(p.Root, func(full string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() || full == p.Root {
			return nil
		}
		if skipDir(d.Name()) {
			return filepath.SkipDir
		}
		rel, _ := filepath.Rel(p.Root, full)
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	sort.Strings(out)
	return out, err
}

// validName allows the characters that are safe in file names on every
// platform and in Alloy's import paths.
var validName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)

// Create makes an empty .alloy file or a folder at rel, with any missing
// parent folders. It returns the cleaned path.
func (p *Project) Create(rel string, folder bool) (string, error) {
	if p.ReadOnly {
		return "", ErrReadOnly
	}
	rel, err := checkName(rel)
	if err != nil {
		return "", err
	}
	if !folder && !strings.HasSuffix(rel, ".alloy") {
		rel += ".alloy"
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	// The deepest folder that exists must be inside the root (no symlinks out).
	dir := path.Dir(rel)
	if folder {
		dir = rel
	}
	existing := dir
	for existing != "." {
		if _, err := os.Lstat(filepath.Join(p.Root, filepath.FromSlash(existing))); err == nil {
			break
		}
		existing = path.Dir(existing)
	}
	if _, err := p.abs(existing); err != nil {
		return "", err
	}
	full := filepath.Join(p.Root, filepath.FromSlash(rel))
	if _, err := os.Lstat(full); err == nil {
		return "", fmt.Errorf("%s already exists: %w", rel, os.ErrExist)
	}
	if err := os.MkdirAll(filepath.Join(p.Root, filepath.FromSlash(dir)), 0o755); err != nil {
		return "", err
	}
	if !folder {
		f, err := os.OpenFile(full, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return "", err
		}
		if err := f.Close(); err != nil {
			return "", err
		}
	}
	return rel, nil
}

// checkName validates a project path typed by the user: no "..", and every
// part a plain name. It returns the cleaned path.
func checkName(rel string) (string, error) {
	rel = strings.TrimSpace(rel)
	if strings.Contains("/"+rel+"/", "/../") {
		return "", &EditError{Msg: "a name cannot contain '..'"}
	}
	rel = strings.Trim(path.Clean("/"+rel), "/")
	if rel == "" || rel == "." {
		return "", &EditError{Msg: "give a name"}
	}
	for _, part := range strings.Split(rel, "/") {
		if !validName.MatchString(part) {
			return "", &EditError{Msg: fmt.Sprintf("%q is not a valid name: use letters, digits, '_', '-' and '.', not starting with '.' or '-'", part)}
		}
	}
	return rel, nil
}

// inside checks that the deepest existing folder of rel is in the project.
func (p *Project) inside(rel string) error {
	existing := rel
	for existing != "." {
		if _, err := os.Lstat(filepath.Join(p.Root, filepath.FromSlash(existing))); err == nil {
			break
		}
		existing = path.Dir(existing)
	}
	_, err := p.abs(existing)
	return err
}

// alloyFilesIn lists the .alloy files at or under rel (a file or a folder),
// and whether the folder holds other files too.
func (p *Project) alloyFilesIn(rel string) (files []string, other bool, err error) {
	full := filepath.Join(p.Root, filepath.FromSlash(rel))
	err = filepath.WalkDir(full, func(f string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		r, _ := filepath.Rel(p.Root, f)
		r = filepath.ToSlash(r)
		switch {
		case strings.HasSuffix(r, ".alloy"):
			files = append(files, r)
		case strings.HasSuffix(r, ".canvas.json"):
		default:
			other = true
		}
		return nil
	})
	return files, other, err
}

// Renamed is the result of Rename.
type Renamed struct {
	Path string `json:"path"`
	// Imports lists the import paths rewritten to follow the move;
	// NotUpdated those that load it but could not be rewritten.
	Imports    []ImportFix `json:"imports"`
	NotUpdated []ImportFix `json:"notUpdated"`
}

// Rename moves a .alloy file or a folder within the project. Canvas
// positions move along, and import.file/import.git paths that loaded what
// moved are rewritten to load it from its new place.
func (p *Project) Rename(from, to string) (*Renamed, error) {
	if p.ReadOnly {
		return nil, ErrReadOnly
	}
	from, err := checkName(from)
	if err != nil {
		return nil, err
	}
	to, err = checkName(to)
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	src, err := p.abs(from)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(src)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		if !strings.HasSuffix(from, ".alloy") {
			return nil, &EditError{Msg: "only .alloy files and folders can be renamed here"}
		}
		if !strings.HasSuffix(to, ".alloy") {
			to += ".alloy"
		}
	}
	if to == from {
		return &Renamed{Path: to, Imports: []ImportFix{}, NotUpdated: []ImportFix{}}, nil
	}
	if st.IsDir() && strings.HasPrefix(to+"/", from+"/") {
		return nil, &EditError{Msg: "a folder cannot move into itself"}
	}
	if err := p.inside(to); err != nil {
		return nil, err
	}
	dst := filepath.Join(p.Root, filepath.FromSlash(to))
	if _, err := os.Lstat(dst); err == nil {
		return nil, fmt.Errorf("%s already exists: %w", to, os.ErrExist)
	}
	files, _, err := p.alloyFilesIn(from)
	if err != nil {
		return nil, err
	}
	layouts := p.Layouts(files)
	// Work out the import fixes before anything moves.
	sources, err := p.readAll()
	if err != nil {
		return nil, err
	}
	before := p.analyzeOptions()
	cfgText, cfgFixes, err := p.moveConfigPaths(from, to)
	if err != nil {
		return nil, err
	}
	after := before
	if cfgText != nil {
		after = p.optionsFrom(cfgText)
	}
	changed, fixed, missed := fixImports(sources, before, after, from, to)
	fixed = append(cfgFixes, fixed...)
	if cfgText != nil {
		changed[ConfigFile] = cfgText
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return nil, err
	}
	if err := os.Rename(src, dst); err != nil {
		return nil, err
	}
	for _, f := range files {
		nf := to + strings.TrimPrefix(f, from)
		if l, ok := layouts[f]; ok {
			_ = p.saveLayout(nf, Layout{Nodes: moveLayoutKeys(l.Nodes, f, nf)})
		}
		if p.LayoutDir != "" {
			_ = os.Remove(p.layoutPath(f))
		}
	}
	for _, f := range sortedKeys(changed) {
		if err := p.writeFile(f, changed[f]); err != nil {
			return nil, fmt.Errorf("moved %s to %s, but updating the imports in %s failed: %w", from, to, f, err)
		}
	}
	if fixed == nil {
		fixed = []ImportFix{}
	}
	if missed == nil {
		missed = []ImportFix{}
	}
	return &Renamed{Path: to, Imports: fixed, NotUpdated: missed}, nil
}

// moveLayoutKeys renames the node IDs of a layout for a file that moved:
// file:<old>/… and, when its folder changed, declare:<old dir>/….
func moveLayoutKeys(nodes map[string]Pos, oldFile, newFile string) map[string]Pos {
	out := map[string]Pos{}
	oldDir, newDir := path.Dir(oldFile), path.Dir(newFile)
	for id, pos := range nodes {
		switch {
		case strings.HasPrefix(id, "file:"+oldFile+"/"):
			id = "file:" + newFile + strings.TrimPrefix(id, "file:"+oldFile)
		case oldDir != newDir && strings.HasPrefix(id, "declare:"):
			rest := strings.TrimPrefix(id, "declare:")
			if oldDir != "." {
				var ok bool
				if rest, ok = strings.CutPrefix(rest, oldDir+"/"); !ok {
					break
				}
			}
			id = "declare:" + path.Join(newDir, rest)
		}
		out[id] = pos
	}
	return out
}

// Delete removes a .alloy file, or a folder that holds only .alloy files
// (and layouts). Git still has the last committed version.
func (p *Project) Delete(rel string, removeRefs bool) ([]Reference, error) {
	if p.ReadOnly {
		return nil, ErrReadOnly
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	rel, full, files, err := p.deletable(rel)
	if err != nil {
		return nil, err
	}
	refs := []Reference{}
	if removeRefs {
		var changed map[string][]byte
		if refs, changed, err = p.references(rel, files, true); err != nil {
			return nil, err
		}
		for _, f := range sortedKeys(changed) {
			if err := p.writeFile(f, changed[f]); err != nil {
				return nil, err
			}
		}
	}
	if err := os.RemoveAll(full); err != nil {
		return nil, err
	}
	if p.LayoutDir != "" {
		for _, f := range files {
			_ = os.Remove(p.layoutPath(f))
		}
	}
	return refs, nil
}

// DeleteReferences lists what Delete(rel, true) would also remove.
func (p *Project) DeleteReferences(rel string) ([]Reference, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	rel, _, files, err := p.deletable(rel)
	if err != nil {
		return nil, err
	}
	refs, _, err := p.references(rel, files, false)
	return refs, err
}

// deletable checks that rel can be deleted and lists its .alloy files.
func (p *Project) deletable(rel string) (string, string, []string, error) {
	rel, err := checkName(rel)
	if err != nil {
		return "", "", nil, err
	}
	full, err := p.abs(rel)
	if err != nil {
		return "", "", nil, err
	}
	st, err := os.Stat(full)
	if err != nil {
		return "", "", nil, err
	}
	if !st.IsDir() && !strings.HasSuffix(rel, ".alloy") {
		return "", "", nil, &EditError{Msg: "only .alloy files and folders can be deleted here"}
	}
	files, other, err := p.alloyFilesIn(rel)
	if err != nil {
		return "", "", nil, err
	}
	if other {
		return "", "", nil, &EditError{Msg: rel + " holds other files than .alloy files: delete it outside the editor"}
	}
	return rel, full, files, nil
}
