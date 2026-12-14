package core

import (
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/grafana/alloy/syntax/ast"
	"github.com/grafana/alloy/syntax/token"
)

// Options are inputs to Analyze besides the files.
type Options struct {
	// Root is the project's absolute path, to turn absolute import paths
	// back into project paths.
	Root string
	// Env holds the values sys.env() gives while resolving import paths (the
	// check run's environment from alloy-canvas.json).
	Env map[string]string
}

// importInfo is what an import block points at, when it is found in the project.
type importInfo struct {
	label  string
	kind   string // file | git | string | http
	target string // project path of the imported file or folder; "" if not resolved
	dir    bool
	note   string // why it is (not) resolved
}

// Import is an import block in a shown file, for the palette and the inspector.
type Import struct {
	Label    string    `json:"label"`
	Kind     string    `json:"kind"`
	Scope    string    `json:"scope"`
	Node     string    `json:"node"`
	Target   string    `json:"target,omitempty"` // project path, when resolved
	Note     string    `json:"note,omitempty"`
	Declares []Declare `json:"declares"`
}

// resolveImport works out which project file or folder an import block loads.
// import.file is followed when its filename can be evaluated (literals,
// sys.env from the check settings, coalesce, string concatenation,
// file.path_join, module_path); import.git when its path exists in this
// project, assuming the repository is this one.
func (a *analyzer) resolveImport(b *ast.BlockStmt, s *source) *importInfo {
	info := &importInfo{label: b.Label, kind: strings.TrimPrefix(b.GetBlockName(), "import.")}
	attr := func(name string) ast.Expr {
		for _, st := range b.Body {
			if at, ok := st.(*ast.AttributeStmt); ok && at.Name.Name == name {
				return at.Value
			}
		}
		return nil
	}
	fileDir := path.Dir(s.path)
	switch info.kind {
	case "file":
		e := attr("filename")
		v, ok := a.eval(e, fileDir)
		if !ok {
			info.note = "filename cannot be worked out here (set the variables it uses in check.env of alloy-canvas.json)"
			return info
		}
		a.locate(info, v, fileDir)
	case "git":
		v, ok := a.eval(attr("path"), fileDir)
		if !ok || strings.HasPrefix(v, "/") {
			info.note = "path cannot be worked out here"
			return info
		}
		a.locate(info, v, ".")
		if info.target != "" {
			info.note = "shown from this project's " + info.target + ", assuming the repository is this one"
		}
	default:
		info.note = "the contents of import." + info.kind + " are not known here"
	}
	return info
}

// locate maps an evaluated path to a project file or folder.
func (a *analyzer) locate(info *importInfo, v, fileDir string) {
	var candidates []string
	if strings.HasPrefix(v, "/") {
		if a.opts.Root == "" {
			info.note = v + " is outside the project"
			return
		}
		rel := strings.TrimPrefix(v, a.opts.Root)
		if rel == v || (rel != "" && !strings.HasPrefix(rel, "/")) {
			info.note = v + " is outside the project"
			return
		}
		candidates = []string{path.Clean("." + rel)}
	} else {
		// Alloy resolves a relative filename against its working directory,
		// which is unknown here: try the importing file's folder, then the root.
		candidates = []string{path.Join(fileDir, v), path.Clean(v)}
	}
	for _, c := range candidates {
		if strings.HasPrefix(c, "../") || c == ".." {
			continue
		}
		if _, ok := a.sources[c]; ok && strings.HasSuffix(c, ".alloy") {
			info.target = c
			return
		}
		for p := range a.sources {
			if c == "." || strings.HasPrefix(p, c+"/") {
				info.target, info.dir = c, true
				return
			}
		}
	}
	info.note = v + " is not found in the project"
}

// eval evaluates the subset of Alloy expressions that import paths use.
func (a *analyzer) eval(e ast.Expr, fileDir string) (string, bool) {
	switch x := e.(type) {
	case *ast.LiteralExpr:
		if x.Kind != token.STRING {
			return "", false
		}
		v, err := strconv.Unquote(x.Value)
		return v, err == nil
	case *ast.ParenExpr:
		return a.eval(x.Inner, fileDir)
	case *ast.IdentifierExpr:
		if x.Ident.Name == "module_path" {
			if a.opts.Root == "" {
				return fileDir, true
			}
			return path.Join(a.opts.Root, fileDir), true
		}
	case *ast.BinaryExpr:
		if x.Kind != token.ADD {
			return "", false
		}
		l, ok1 := a.eval(x.Left, fileDir)
		r, ok2 := a.eval(x.Right, fileDir)
		return l + r, ok1 && ok2
	case *ast.CallExpr:
		fn, _ := refPath(x.Value)
		if fn == "" {
			if id, ok := x.Value.(*ast.IdentifierExpr); ok {
				fn = id.Ident.Name
			}
		}
		switch fn {
		case "sys.env", "env":
			if len(x.Args) != 1 {
				return "", false
			}
			name, ok := a.eval(x.Args[0], fileDir)
			if !ok {
				return "", false
			}
			v, ok := a.opts.Env[name]
			return v, ok && v != ""
		case "coalesce":
			for _, arg := range x.Args {
				if v, ok := a.eval(arg, fileDir); ok && v != "" {
					return v, true
				}
			}
		case "file.path_join":
			parts := make([]string, 0, len(x.Args))
			for _, arg := range x.Args {
				v, ok := a.eval(arg, fileDir)
				if !ok {
					return "", false
				}
				parts = append(parts, v)
			}
			return path.Join(parts...), true
		}
	}
	return "", false
}

// importedDeclare finds the declare a component <label>.<name> refers to.
func (a *analyzer) importedDeclare(info *importInfo, name string) *declareInfo {
	if info == nil || info.target == "" {
		return nil
	}
	if info.dir {
		// Alloy loads only the .alloy files directly in the folder.
		return a.declares[info.target][name]
	}
	if d := a.declares[path.Dir(info.target)][name]; d != nil && d.file == info.target {
		return d
	}
	return nil
}

// importDeclares lists the declares an import makes available.
func (a *analyzer) importDeclares(info *importInfo) []Declare {
	out := []Declare{}
	if info.target == "" {
		return out
	}
	ns := info.target
	if !info.dir {
		ns = path.Dir(info.target)
	}
	for _, d := range a.declares[ns] {
		if !info.dir && d.file != info.target {
			continue
		}
		out = append(out, Declare{
			Name: d.name, Namespace: ns, File: d.file,
			Arguments: append([]string{}, d.arguments...), Exports: append([]string{}, d.exports...),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
