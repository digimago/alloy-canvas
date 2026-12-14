package core

import (
	"regexp"
	"unicode/utf8"
)

// RegexMode says how Alloy applies an expression, which differs per block.
type RegexMode string

const (
	// RegexFirst: the first match anywhere in the line, as stage.regex,
	// stage.drop and stage.multiline do (regexp.FindStringSubmatch).
	RegexFirst RegexMode = "first"
	// RegexAll: every match, as stage.replace does.
	RegexAll RegexMode = "all"
	// RegexRelabel: the whole value must match, as relabel rules do: the
	// expression is wrapped in ^(?:…)$ and replacement expands $1, ${name}.
	RegexRelabel RegexMode = "relabel"
)

// MaxRegexLines is the most sample lines one test looks at.
const MaxRegexLines = 2000

// RegexTest is a request to try an expression on sample lines.
type RegexTest struct {
	Pattern     string    `json:"pattern"`
	Mode        RegexMode `json:"mode"`
	Lines       []string  `json:"lines"`
	Replacement *string   `json:"replacement,omitempty"` // relabel only; default "$1"
}

// Span is a part of a line, in UTF-16 offsets (as JavaScript counts).
type Span struct {
	From int `json:"from"`
	To   int `json:"to"`
}

// Group is one capture group of a match.
type Group struct {
	Name  string `json:"name,omitempty"` // empty for an unnamed group
	Index int    `json:"index"`
	Value string `json:"value"`
	Span  *Span  `json:"span,omitempty"` // nil when the group took no part in the match
}

// Match is one match in a line.
type Match struct {
	Span   Span    `json:"span"`
	Groups []Group `json:"groups"`
}

// LineResult is what the expression does with one line.
type LineResult struct {
	Matches  []Match `json:"matches"`
	Replaced *string `json:"replaced,omitempty"` // relabel: the replacement, when the line matched
}

// RegexResult answers a RegexTest. Error is set when the expression does not compile.
type RegexResult struct {
	Error   string       `json:"error,omitempty"`
	Groups  []string     `json:"groups"` // names of the capture groups, "" for unnamed ones
	Lines   []LineResult `json:"lines"`
	Clipped bool         `json:"clipped,omitempty"` // more lines than MaxRegexLines were sent
}

// TestRegex runs t with Go's regexp package, the engine Alloy uses (RE2 syntax).
func TestRegex(t RegexTest) RegexResult {
	expr := t.Pattern
	if t.Mode == RegexRelabel {
		expr = "^(?:" + expr + ")$"
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return RegexResult{Error: err.Error(), Groups: []string{}, Lines: []LineResult{}}
	}
	res := RegexResult{Groups: re.SubexpNames()[1:], Lines: []LineResult{}}
	lines := t.Lines
	if len(lines) > MaxRegexLines {
		lines, res.Clipped = lines[:MaxRegexLines], true
	}
	repl := "$1"
	if t.Replacement != nil {
		repl = *t.Replacement
	}
	for _, line := range lines {
		var idx [][]int
		switch t.Mode {
		case RegexAll:
			idx = re.FindAllStringSubmatchIndex(line, -1)
		default:
			if m := re.FindStringSubmatchIndex(line); m != nil {
				idx = [][]int{m}
			}
		}
		lr := LineResult{Matches: []Match{}}
		u := utf16Offsets(line)
		for _, m := range idx {
			lr.Matches = append(lr.Matches, toMatch(re, line, m, u))
		}
		if t.Mode == RegexRelabel && len(idx) == 1 {
			out := string(re.ExpandString(nil, repl, line, idx[0]))
			lr.Replaced = &out
		}
		res.Lines = append(res.Lines, lr)
	}
	return res
}

func toMatch(re *regexp.Regexp, line string, m []int, u []int) Match {
	names := re.SubexpNames()
	mt := Match{Span: Span{u[m[0]], u[m[1]]}, Groups: []Group{}}
	for g := 1; g < len(names); g++ {
		grp := Group{Name: names[g], Index: g}
		if m[2*g] >= 0 {
			grp.Value = line[m[2*g]:m[2*g+1]]
			grp.Span = &Span{u[m[2*g]], u[m[2*g+1]]}
		}
		mt.Groups = append(mt.Groups, grp)
	}
	return mt
}

// utf16Offsets maps each byte offset of s (and len(s)) to its UTF-16 offset.
func utf16Offsets(s string) []int {
	u := make([]int, len(s)+1)
	n := 0
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		for j := 0; j < size; j++ {
			u[i+j] = n
		}
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
		i += size
	}
	u[len(s)] = n
	return u
}
