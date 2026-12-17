package core

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/grafana/alloy/syntax/ast"
	"github.com/grafana/alloy/syntax/parser"
	"github.com/grafana/alloy/syntax/token"
)

// Codes of the hints about function calls.
const (
	ProblemQuotedCall = "quoted-call"  // a function call written as text in quotes
	ProblemArgCount   = "arg-count"    // a function called with too few or too many arguments
	ProblemListInList = "list-in-list" // a function that returns a list, put in [ ]
)

// hints checks the function calls in a node's attributes, nested blocks
// included: calls written as quoted text, wrong argument counts, and lists
// wrapped in a list. path is the nested block the body belongs to.
func (a *analyzer) hints(node string, path []BlockRef, body ast.Body, s *source) {
	count := map[string]int{}
	for _, st := range body {
		switch x := st.(type) {
		case *ast.AttributeStmt:
			a.attrHints(node, path, x, s)
		case *ast.BlockStmt:
			name := x.GetBlockName()
			sub := append(append([]BlockRef{}, path...), BlockRef{Name: name, Index: count[name]})
			count[name]++
			a.hints(node, sub, x.Body, s)
		}
	}
}

func (a *analyzer) attrHints(node string, path []BlockRef, at *ast.AttributeStmt, s *source) {
	v := at.Value
	from, to := ast.StartPos(v).Offset(), ast.EndPos(v).Offset()+1
	whole := string(s.src[from:to])
	// A fix replaces the text of n with text: as a new attribute value, and
	// as the same change in the file.
	fix := func(label, value string, n ast.Node, text string) *Fix {
		r := s.rng(ast.StartPos(n).Offset(), ast.EndPos(n).Offset()+1)
		return &Fix{Label: label, Path: path, Name: at.Name.Name, Value: value, Edit: &TextEdit{From: r.From, To: r.To, Text: text}}
	}
	add := func(sev, code, msg string, n ast.Node, f *Fix) {
		a.problemsLater = append(a.problemsLater, Problem{
			Severity: sev, Message: msg, File: s.path, Node: node, Code: code, Fix: f,
			Range: s.rng(ast.StartPos(n).Offset(), ast.EndPos(n).Offset()+1),
		})
	}
	// The whole value is [one element]: a list-returning call there (quoted or
	// not) is better used as the value itself.
	var only ast.Expr
	if arr, ok := v.(*ast.ArrayExpr); ok && len(arr.Elements) == 1 {
		only = arr.Elements[0]
	}

	ast.Walk(visitFunc(func(n ast.Node) {
		switch x := n.(type) {
		case *ast.LiteralExpr:
			code, f, ok := quotedCall(x)
			if !ok {
				return
			}
			lf, lt := ast.StartPos(x).Offset()-from, ast.EndPos(x).Offset()+1-from
			value := whole[:lf] + code + whole[lt:]
			msg := fmt.Sprintf("This is text in quotes, not a function call: Alloy uses it literally, as the text “%s”. Remove the quotes to call %s.", code, f.Name)
			var target ast.Node = x
			if only == ast.Expr(x) && f.List {
				value, target = code, v
				msg += fmt.Sprintf(" %s returns a list itself, so it becomes the whole value, without [ ].", f.Name)
			}
			add("warning", ProblemQuotedCall, msg, x, fix("Make it a function call", value, target, code))
		case *ast.CallExpr:
			name, ok := calleeName(x.Value)
			f, known := stdlibByName[name]
			if !ok || !known {
				return
			}
			if n, lo, hi := len(x.Args), f.minArgs(), f.maxArgs(); n < lo || (hi >= 0 && n > hi) {
				add("error", ProblemArgCount, argCountMessage(f, n), x, nil)
			}
			if only == ast.Expr(x) && f.List {
				add("warning", ProblemListInList,
					fmt.Sprintf("%s returns a list itself: here it is put inside another list. Use it as the whole value, without [ ].", f.Name),
					v, fix("Use it as the whole value", s.text(x), v, s.text(x)))
			}
		}
	}), v)
}

func argCountMessage(f StdlibFunc, n int) string {
	want := strconv.Itoa(len(f.Params))
	switch lo, hi := f.minArgs(), f.maxArgs(); {
	case hi < 0:
		want = fmt.Sprintf("at least %d", lo)
	case lo == 1 && hi == 1:
		want = "1"
	}
	noun := "arguments"
	if want == "1" {
		noun = "argument"
	}
	return fmt.Sprintf("%s needs %s %s (%s), but has %d. Alloy accepts this in validate, but the component fails when it runs.",
		f.Name, want, noun, strings.Join(f.Params, ", "), n)
}

// quotedCall reports whether a string literal holds a call of a standard
// library function, such as "string.split(sys.env(\"X\"), \",\")".
func quotedCall(lit *ast.LiteralExpr) (code string, f StdlibFunc, ok bool) {
	if lit.Kind != token.STRING {
		return "", f, false
	}
	text, err := strconv.Unquote(lit.Value)
	if err != nil {
		return "", f, false
	}
	text = strings.TrimSpace(text)
	e, err := parser.ParseExpression(text)
	if err != nil {
		return "", f, false
	}
	call, isCall := e.(*ast.CallExpr)
	if !isCall {
		return "", f, false
	}
	name, named := calleeName(call.Value)
	f, known := stdlibByName[name]
	return text, f, named && known
}

// calleeName is the dotted name of a called function: string.split.
func calleeName(e ast.Expr) (string, bool) {
	switch x := e.(type) {
	case *ast.IdentifierExpr:
		return x.Ident.Name, true
	case *ast.AccessExpr:
		if p, ok := calleeName(x.Value); ok {
			return p + "." + x.Name.Name, true
		}
	}
	return "", false
}

type visitFunc func(ast.Node)

func (v visitFunc) Visit(n ast.Node) ast.Visitor {
	if n != nil {
		v(n)
	}
	return v
}
