// Spike S2: do edits keep comments with the right block?
//
// Four edits are applied to a file, each on its own, in two ways:
//
//   - ast:    change the AST and print it with the file's original comments;
//   - splice: use the AST only to find byte ranges, edit the original text,
//     then parse + print the result (equal to `alloy fmt`, see S1).
//
// Output goes to out/<approach>-<edit>.alloy so it can be diffed by hand.
package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/grafana/alloy/syntax/ast"
	"github.com/grafana/alloy/syntax/parser"
	"github.com/grafana/alloy/syntax/printer"
)

const newBlock = `loki.relabel "new" {
	forward_to = []
}`

type edit struct {
	name   string
	ast    func(f *ast.File) error
	splice func(src []byte, f *ast.File) ([]byte, error)
}

func main() {
	path := "../../testdata/edge/comments-everywhere.alloy"
	if len(os.Args) > 1 {
		path = os.Args[1]
	}
	src, err := os.ReadFile(path)
	must(err)
	_ = os.MkdirAll("out", 0o755)

	edits := []edit{
		{"1-add-block-after-source", astAddAfter, spliceAddAfter},
		{"2-remove-source-block", astRemove, spliceRemove},
		{"3-set-path-targets", astSetAttr, spliceSetAttr},
		{"4-append-forward-to", astAppend, spliceAppend},
	}
	for _, e := range edits {
		f, err := parser.ParseFile(path, src)
		must(err)
		var out []byte
		if err := e.ast(f); err != nil {
			out = []byte("ERROR: " + err.Error())
		} else {
			out = print(f)
		}
		_ = os.WriteFile(filepath.Join("out", "ast-"+e.name+".alloy"), out, 0o644)

		f, _ = parser.ParseFile(path, src)
		edited, err := e.splice(src, f)
		if err == nil {
			edited, err = format(edited)
		}
		if err != nil {
			edited = []byte("ERROR: " + err.Error())
		}
		_ = os.WriteFile(filepath.Join("out", "splice-"+e.name+".alloy"), edited, 0o644)
		fmt.Println("wrote", e.name)
	}
}

// ---- helpers ----

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func print(f *ast.File) []byte {
	var b bytes.Buffer
	if err := printer.Fprint(&b, f); err != nil {
		return []byte("PRINT ERROR: " + err.Error())
	}
	return b.Bytes()
}

func format(src []byte) ([]byte, error) {
	f, err := parser.ParseFile("edited.alloy", src)
	if err != nil {
		return nil, err
	}
	return print(f), nil
}

func findBlock(body ast.Body, name, label string) (int, *ast.BlockStmt) {
	for i, s := range body {
		if b, ok := s.(*ast.BlockStmt); ok && b.GetBlockName() == name && b.Label == label {
			return i, b
		}
	}
	return -1, nil
}

func findAttr(body ast.Body, name string) *ast.AttributeStmt {
	for _, s := range body {
		if a, ok := s.(*ast.AttributeStmt); ok && a.Name.Name == name {
			return a
		}
	}
	return nil
}

func parseStmt(text string) ast.Stmt {
	f, err := parser.ParseFile("snippet.alloy", []byte(text))
	must(err)
	return f.Body[0]
}

// lineStart returns the offset of the start of the line containing off.
func lineStart(src []byte, off int) int {
	return bytes.LastIndexByte(src[:off], '\n') + 1
}

// lineEnd returns the offset just past the newline ending the line containing off.
func lineEnd(src []byte, off int) int {
	i := bytes.IndexByte(src[off:], '\n')
	if i < 0 {
		return len(src)
	}
	return off + i + 1
}

// leadingCommentStart returns where a statement's own leading comments begin:
// the comment group that ends on the line directly above the statement.
func leadingCommentStart(src []byte, f *ast.File, stmtStart int) int {
	start := lineStart(src, stmtStart)
	for i := len(f.Comments) - 1; i >= 0; i-- {
		g := f.Comments[i]
		end := ast.EndPos(g).Offset()
		if end >= start {
			continue
		}
		// Only blank-free: the line after the group must be the statement line.
		if lineEnd(src, end) == start {
			return lineStart(src, ast.StartPos(g).Offset())
		}
		break
	}
	return start
}

func replace(src []byte, from, to int, text string) []byte {
	out := append([]byte{}, src[:from]...)
	out = append(out, text...)
	return append(out, src[to:]...)
}

// ---- edit 1: add a block after loki.source.file "app" ----

func astAddAfter(f *ast.File) error {
	i, _ := findBlock(f.Body, "loki.source.file", "app")
	nb := parseStmt(newBlock)
	f.Body = append(f.Body[:i+1], append(ast.Body{nb}, f.Body[i+1:]...)...)
	return nil
}

func spliceAddAfter(src []byte, f *ast.File) ([]byte, error) {
	_, b := findBlock(f.Body, "loki.source.file", "app")
	at := lineEnd(src, b.RCurlyPos.Offset())
	return replace(src, at, at, "\n"+newBlock+"\n"), nil
}

// ---- edit 2: remove loki.source.file "app" (its leading comment goes too) ----

func astRemove(f *ast.File) error {
	i, _ := findBlock(f.Body, "loki.source.file", "app")
	f.Body = append(f.Body[:i], f.Body[i+1:]...)
	return nil
}

func spliceRemove(src []byte, f *ast.File) ([]byte, error) {
	_, b := findBlock(f.Body, "loki.source.file", "app")
	from := leadingCommentStart(src, f, b.NamePos.Offset())
	to := lineEnd(src, b.RCurlyPos.Offset())
	// Also eat one following blank line so spacing stays the same.
	if to < len(src) && src[to] == '\n' {
		to++
	}
	return replace(src, from, to, ""), nil
}

// ---- edit 3: set local.file_match "app" path_targets ----

const newTargets = `[{"__path__" = "/var/log/app/*.log"}]`

func astSetAttr(f *ast.File) error {
	_, b := findBlock(f.Body, "local.file_match", "app")
	a := findAttr(b.Body, "path_targets")
	e, err := parser.ParseExpression(newTargets)
	if err != nil {
		return err
	}
	a.Value = e
	return nil
}

func spliceSetAttr(src []byte, f *ast.File) ([]byte, error) {
	_, b := findBlock(f.Body, "local.file_match", "app")
	a := findAttr(b.Body, "path_targets")
	return replace(src, ast.StartPos(a.Value).Offset(), ast.EndPos(a.Value).Offset()+1, newTargets), nil
}

// ---- edit 4: append to loki.source.file "app" forward_to ----

const newRef = "loki.relabel.new.receiver"

func astAppend(f *ast.File) error {
	_, b := findBlock(f.Body, "loki.source.file", "app")
	a := findAttr(b.Body, "forward_to")
	arr, ok := a.Value.(*ast.ArrayExpr)
	if !ok {
		return fmt.Errorf("forward_to is %T", a.Value)
	}
	e, err := parser.ParseExpression(newRef)
	if err != nil {
		return err
	}
	arr.Elements = append(arr.Elements, e)
	return nil
}

func spliceAppend(src []byte, f *ast.File) ([]byte, error) {
	_, b := findBlock(f.Body, "loki.source.file", "app")
	a := findAttr(b.Body, "forward_to")
	arr, ok := a.Value.(*ast.ArrayExpr)
	if !ok {
		return nil, fmt.Errorf("forward_to is %T", a.Value)
	}
	at := arr.RBrackPos.Offset()
	if len(arr.Elements) == 0 {
		return replace(src, at, at, newRef), nil
	}
	// Insert right after the last element, adding the comma it needs. Any
	// trailing comma or comment after the last element stays where it is.
	last := ast.EndPos(arr.Elements[len(arr.Elements)-1]).Offset() + 1
	text := ", " + newRef
	if strings.Contains(string(src[last:at]), "\n") {
		text = ",\n" + newRef // multi-line array: new element on its own line
		if strings.HasPrefix(strings.TrimLeft(string(src[last:at]), " \t"), ",") {
			// Existing trailing comma: insert after it instead.
			comma := last + strings.Index(string(src[last:at]), ",")
			return replace(src, comma+1, comma+1, "\n"+newRef+","), nil
		}
	}
	return replace(src, last, last, text), nil
}
