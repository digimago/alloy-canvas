package core

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Hash identifies a file version; edits name the version they were made on.
func Hash(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:12])
}

// ErrConflict means a file changed on disk since the client read it.
var ErrConflict = errors.New("the file changed on disk since it was loaded; reload to get the current version")

// ErrReadOnly means the project cannot be written.
var ErrReadOnly = errors.New("this project is opened read-only")

// Change is one file write, with the text before it, for undo.
type Change struct {
	Path   string `json:"path"`
	Before string `json:"before"`
	After  string `json:"after"`
}

// FileWrite is a whole-file write from the client (code panel, undo/redo).
type FileWrite struct {
	Path string `json:"path"`
	Text string `json:"text"`
	Base string `json:"base"` // Hash of the version the text replaces
}

// CheckWritable decides ReadOnly by trying to create a file in the root.
func (p *Project) CheckWritable() {
	f, err := os.CreateTemp(p.Root, ".alloy-canvas-probe-*")
	if err != nil {
		p.ReadOnly = true
		return
	}
	f.Close()
	os.Remove(f.Name())
}

func (p *Project) readAll() (map[string][]byte, error) {
	all, err := p.Files()
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{}
	for _, f := range all {
		b, err := os.ReadFile(filepath.Join(p.Root, filepath.FromSlash(f)))
		if err != nil {
			return nil, err
		}
		files[f] = b
	}
	return files, nil
}

// checkBase compares a client's base hash with the file on disk.
func checkBase(files map[string][]byte, rel, base string) error {
	cur, ok := files[rel]
	if !ok {
		if base == "" {
			return nil // new file
		}
		return ErrConflict
	}
	if base != Hash(cur) {
		return fmt.Errorf("%s: %w", rel, ErrConflict)
	}
	return nil
}

// ApplyOps runs edit operations on the project and writes the result.
// bases maps file paths to the hash the client last saw; every file that an
// op changes must have a matching base.
func (p *Project) ApplyOps(ops []Op, bases map[string]string) ([]Change, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ReadOnly {
		return nil, ErrReadOnly
	}
	files, err := p.readAll()
	if err != nil {
		return nil, err
	}
	changed, err := Apply(files, ops)
	if err != nil {
		return nil, err
	}
	for rel := range changed {
		if err := checkBase(files, rel, bases[rel]); err != nil {
			return nil, err
		}
	}
	var out []Change
	for rel, text := range changed {
		if err := p.writeFile(rel, text); err != nil {
			return out, err
		}
		out = append(out, Change{Path: rel, Before: string(files[rel]), After: string(text)})
	}
	return out, nil
}

// WriteFiles writes whole files as given (no formatting: the user may be in
// the middle of typing).
func (p *Project) WriteFiles(ws []FileWrite) ([]Change, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ReadOnly {
		return nil, ErrReadOnly
	}
	files, err := p.readAll()
	if err != nil {
		return nil, err
	}
	for _, w := range ws {
		if !strings.HasSuffix(w.Path, ".alloy") {
			return nil, &EditError{Msg: w.Path + " is not an .alloy file"}
		}
		if err := checkBase(files, cleanRel(w.Path), w.Base); err != nil {
			return nil, err
		}
	}
	var out []Change
	for _, w := range ws {
		rel := cleanRel(w.Path)
		if string(files[rel]) == w.Text {
			continue
		}
		if err := p.writeFile(rel, []byte(w.Text)); err != nil {
			return out, err
		}
		out = append(out, Change{Path: rel, Before: string(files[rel]), After: w.Text})
	}
	return out, nil
}

func cleanRel(rel string) string { return path.Clean("/" + filepath.ToSlash(rel))[1:] }

// writeFile replaces a file atomically, keeping its mode.
func (p *Project) writeFile(rel string, data []byte) error {
	rel = cleanRel(rel)
	full := filepath.Join(p.Root, filepath.FromSlash(rel))
	dir := filepath.Dir(full)
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	if realDir != p.Root && !strings.HasPrefix(realDir, p.Root+string(filepath.Separator)) {
		return ErrOutside
	}
	mode := os.FileMode(0o644)
	if st, err := os.Stat(full); err == nil {
		mode = st.Mode().Perm()
	}
	tmp, err := os.CreateTemp(realDir, ".alloy-canvas-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(realDir, filepath.Base(full)))
}

func sidecar(rel string) string { return rel + ".canvas.json" }

// layoutPath is where a file's layout is kept outside the repository.
func (p *Project) layoutPath(rel string) string {
	return filepath.Join(p.LayoutDir, filepath.FromSlash(sidecar(cleanRel(rel))))
}

// Layouts reads the layouts of the given files: from the layout folder, or
// else from a <file>.canvas.json in the repository (an older or shared one).
func (p *Project) Layouts(files []string) map[string]Layout {
	out := map[string]Layout{}
	for _, f := range files {
		var paths []string
		if p.LayoutDir != "" {
			paths = append(paths, p.layoutPath(f))
		}
		paths = append(paths, filepath.Join(p.Root, filepath.FromSlash(sidecar(f))))
		for _, path := range paths {
			b, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			var l Layout
			if json.Unmarshal(b, &l) == nil && l.Nodes != nil {
				out[f] = l
			}
			break
		}
	}
	return out
}

// SaveLayout writes a file's sidecar; an empty layout removes it.
func (p *Project) SaveLayout(file string, l Layout) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ReadOnly {
		return ErrReadOnly
	}
	return p.saveLayout(file, l)
}

func (p *Project) saveLayout(file string, l Layout) error {
	file = cleanRel(file)
	if !strings.HasSuffix(file, ".alloy") {
		return &EditError{Msg: "layout must belong to an .alloy file"}
	}
	if _, err := p.abs(file); err != nil {
		return err
	}
	if p.LayoutDir != "" {
		// An empty layout is written too: it hides a sidecar in the repository.
		if l.Nodes == nil {
			l.Nodes = map[string]Pos{}
		}
		l.Version = 1
		b, err := json.MarshalIndent(l, "", "  ")
		if err != nil {
			return err
		}
		full := p.layoutPath(file)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		tmp := full + ".tmp"
		if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
			return err
		}
		return os.Rename(tmp, full)
	}
	if len(l.Nodes) == 0 {
		err := os.Remove(filepath.Join(p.Root, filepath.FromSlash(sidecar(file))))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	l.Version = 1
	b, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	return p.writeFile(sidecar(file), append(b, '\n'))
}
