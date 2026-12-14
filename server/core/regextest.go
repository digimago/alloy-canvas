package core

import (
	"errors"
	"fmt"
	"regexp"
	"regexp/syntax"
	"strings"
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

// RegexResult answers a RegexTest. Error is set when the expression does not
// compile: Problem then says in plain words what is wrong and where.
type RegexResult struct {
	Error   string        `json:"error,omitempty"`
	Problem *RegexProblem `json:"problem,omitempty"`
	// Warnings point at likely mistakes in an expression that does compile.
	Warnings []string     `json:"warnings,omitempty"`
	Groups   []string     `json:"groups"` // names of the capture groups, "" for unnamed ones
	Lines    []LineResult `json:"lines"`
	Clipped  bool         `json:"clipped,omitempty"` // more lines than MaxRegexLines were sent
}

// TestRegex runs t with Go's regexp package, the engine Alloy uses (RE2 syntax).
func TestRegex(t RegexTest) RegexResult {
	expr := t.Pattern
	if t.Mode == RegexRelabel {
		expr = "^(?:" + expr + ")$"
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return RegexResult{Error: err.Error(), Problem: explainRegex(t.Pattern, err), Warnings: regexWarnings(t.Pattern), Groups: []string{}, Lines: []LineResult{}}
	}
	res := RegexResult{Groups: re.SubexpNames()[1:], Lines: []LineResult{}, Warnings: regexWarnings(t.Pattern)}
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

// RegexProblem explains why an expression does not compile.
type RegexProblem struct {
	What string `json:"what"`           // what is wrong, in plain words
	Hint string `json:"hint,omitempty"` // how to fix it
	// Span is the offending part of the pattern (UTF-16 offsets), when known.
	Span *Span `json:"span,omitempty"`
}

var regexExplain = map[syntax.ErrorCode][2]string{
	syntax.ErrMissingParen:          {"A ( group is never closed.", "Add the missing ), or write \\( to match a literal parenthesis."},
	syntax.ErrUnexpectedParen:       {"This ) has no ( to close.", "Remove it, or write \\) to match a literal parenthesis."},
	syntax.ErrMissingBracket:        {"A [ character class is never closed with ].", "Add the missing ], or write \\[ to match a literal bracket."},
	syntax.ErrInvalidEscape:         {"This escape does not exist in Go's regular expressions.", "Escapes like \\d, \\s, \\w, \\b and \\. work; for a literal backslash write \\\\."},
	syntax.ErrInvalidPerlOp:         {"This (? syntax is not supported.", "Alloy uses Go's regular expressions (RE2): lookahead and lookbehind ((?=, (?!, (?<=, (?<!) and backreferences do not exist. Named groups are written (?P<name>…) or (?<name>…)."},
	syntax.ErrInvalidNamedCapture:   {"This group name is not valid.", "Write (?P<name>…) with a name of letters, digits and _ only, and use each name once."},
	syntax.ErrMissingRepeatArgument: {"A *, +, ? or {n} has nothing in front of it to repeat.", "Put what should repeat before it, or escape it (\\*, \\+, \\?) to match the character itself."},
	syntax.ErrInvalidRepeatOp:       {"Two repeat operators follow each other.", "Use one of them, for example .* or .+?; to match the character itself, escape it."},
	syntax.ErrInvalidRepeatSize:     {"A {n,m} repeat count is invalid.", "Counts go up to 1000 and the first must not be larger than the second."},
	syntax.ErrInvalidCharRange:      {"A range in a character class is backwards or invalid.", "Write ranges low to high, like [a-z]; put - first or last to match a dash: [a-z-]."},
	syntax.ErrInvalidCharClass:      {"This character class is not valid.", "Check the [:name:] or \\p{…} inside it."},
	syntax.ErrTrailingBackslash:     {"The expression ends with a single \\.", "Remove it, or write \\\\ to match a backslash."},
	syntax.ErrNestingDepth:          {"The expression is nested too deeply.", ""},
	syntax.ErrLarge:                 {"The expression is too large.", "Use fewer or smaller repeat counts."},
	syntax.ErrInvalidUTF8:           {"The expression contains invalid UTF-8.", ""},
}

// explainRegex turns a compile error into words and the place in pattern.
func explainRegex(pattern string, err error) *RegexProblem {
	var se *syntax.Error
	if !errors.As(err, &se) {
		return &RegexProblem{What: err.Error()}
	}
	p := &RegexProblem{What: se.Error()}
	if e, ok := regexExplain[se.Code]; ok {
		p.What, p.Hint = e[0], e[1]
	}
	// Go reports the whole expression for parentheses: find the culprit.
	if se.Code == syntax.ErrMissingParen || se.Code == syntax.ErrUnexpectedParen {
		open, stray := parens(pattern)
		at := -1
		switch {
		case se.Code == syntax.ErrUnexpectedParen && stray >= 0:
			at = stray
		case se.Code == syntax.ErrMissingParen && len(open) > 0:
			at = open[len(open)-1]
			if len(open) > 1 {
				p.What = fmt.Sprintf("%d ( groups are never closed; the last one is marked.", len(open))
			}
		}
		if at >= 0 {
			from := utf16Len(pattern[:at])
			p.Span = &Span{From: from, To: from + 1}
			return p
		}
	}
	// The fragment Go reports; the first place it occurs is the best guess.
	if frag := se.Expr; frag != "" {
		if i := strings.Index(pattern, frag); i >= 0 {
			from := utf16Len(pattern[:i])
			p.Span = &Span{From: from, To: from + utf16Len(frag)}
		}
	}
	return p
}

// parens finds the unclosed ( (byte offsets, in order) and the first ) without
// a (, skipping escapes and character classes.
func parens(pattern string) (open []int, stray int) {
	stray = -1
	inClass := false
	for i := 0; i < len(pattern); i++ {
		switch c := pattern[i]; {
		case c == '\\':
			i++
		case inClass:
			if c == ']' {
				inClass = false
			}
		case c == '[':
			inClass = true
			// A ] right after [ or [^ is a literal.
			if i+1 < len(pattern) && pattern[i+1] == '^' {
				i++
			}
			if i+1 < len(pattern) && pattern[i+1] == ']' {
				i++
			}
		case c == '(':
			open = append(open, i)
		case c == ')':
			if len(open) > 0 {
				open = open[:len(open)-1]
			} else if stray < 0 {
				stray = i
			}
		}
	}
	return open, stray
}

// regexWarnings points at slips that still compile.
func regexWarnings(pattern string) []string {
	var out []string
	t := strings.TrimSpace(pattern)
	if len(t) >= 2 && (t[0] == '"' && t[len(t)-1] == '"' || t[0] == '`' && t[len(t)-1] == '`') {
		out = append(out, "The expression starts and ends with a quote, so the quotes have to be in the text. The app adds the quotes or backticks itself: leave them out.")
	}
	if strings.Contains(pattern, `\\d`) || strings.Contains(pattern, `\\s`) || strings.Contains(pattern, `\\w`) || strings.Contains(pattern, `\\.`) {
		out = append(out, `\\d, \\s, \\w and \\. match a backslash followed by a letter. Copied from a "..." string? Write one backslash here (\d): the app escapes it when needed.`)
	}
	return out
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}
