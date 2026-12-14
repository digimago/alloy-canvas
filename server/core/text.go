package core

import (
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/grafana/alloy/syntax/ast"
)

// source is a file's text with what is needed to turn byte offsets into
// ranges and to find comments.
type source struct {
	path     string
	src      []byte
	utf16    []int // utf16[i] = UTF-16 offset of byte offset i
	lines    []int // byte offset of the start of each line
	comments []commentSpan
}

type commentSpan struct {
	from, to int // byte offsets, to exclusive
}

func newSource(path string, src []byte) *source {
	s := &source{path: path, src: src, utf16: make([]int, len(src)+1), lines: []int{0}}
	u := 0
	for i := 0; i < len(src); {
		r, size := utf8.DecodeRune(src[i:])
		for j := 0; j < size; j++ {
			s.utf16[i+j] = u
		}
		if r >= 0x10000 {
			u += 2
		} else {
			u++
		}
		if r == '\n' {
			s.lines = append(s.lines, i+1)
		}
		i += size
	}
	s.utf16[len(src)] = u
	return s
}

func (s *source) setComments(groups []ast.CommentGroup) {
	for _, g := range groups {
		if len(g) == 0 {
			continue
		}
		s.comments = append(s.comments, commentSpan{
			from: ast.StartPos(g).Offset(),
			to:   ast.EndPos(g).Offset() + 1,
		})
	}
}

func (s *source) line(off int) int {
	return sort.Search(len(s.lines), func(i int) bool { return s.lines[i] > off })
}

func (s *source) clamp(off int) int {
	return max(0, min(off, len(s.src)))
}

// rng makes a Range from byte offsets [from, to).
func (s *source) rng(from, to int) Range {
	from, to = s.clamp(from), s.clamp(to)
	return Range{From: s.utf16[from], To: s.utf16[to], Line: s.line(from)}
}

func (s *source) text(n ast.Node) string {
	return string(s.src[s.clamp(ast.StartPos(n).Offset()):s.clamp(ast.EndPos(n).Offset()+1)])
}

// onlySpaceBefore reports whether only spaces/tabs precede off on its line.
func (s *source) onlySpaceBefore(off int) bool {
	start := s.lines[s.line(off)-1]
	return strings.TrimLeft(string(s.src[start:off]), " \t") == ""
}

// leadingComment returns the comment group that ends on the line directly
// above the statement starting at off, if it starts on a line of its own.
func (s *source) leadingComment(off int) string {
	stmtLine := s.line(off)
	for i := len(s.comments) - 1; i >= 0; i-- {
		c := s.comments[i]
		if c.to > off {
			continue
		}
		if s.line(c.to-1) != stmtLine-1 || !s.onlySpaceBefore(c.from) {
			return ""
		}
		return string(s.src[c.from:c.to])
	}
	return ""
}

// hasComment reports whether a comment lies in the byte range [from, to).
func (s *source) hasComment(from, to int) bool {
	for _, c := range s.comments {
		if c.from < to && c.to > from {
			return true
		}
	}
	return false
}

// entries splits a plain object or array literal into its items. Anything
// else (a reference, a call, a literal holding comments, which rows would
// lose) gives "", nil: the inspector then edits the whole expression.
func entries(e ast.Expr, s *source) (string, []Entry) {
	from, to := ast.StartPos(e).Offset(), ast.EndPos(e).Offset()+1
	switch x := e.(type) {
	case *ast.ObjectExpr:
		if s.hasComment(from, to) {
			return "", nil
		}
		var out []Entry
		for _, f := range x.Fields {
			out = append(out, Entry{Key: f.Name.Name, Text: s.text(f.Value)})
		}
		return "map", out
	case *ast.ArrayExpr:
		if s.hasComment(from, to) {
			return "", nil
		}
		var out []Entry
		for _, el := range x.Elements {
			out = append(out, Entry{Text: s.text(el)})
		}
		return "list", out
	}
	return "", nil
}
