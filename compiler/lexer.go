package compiler

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// Pos is a 1-based source position.
type Pos struct{ Line, Col, File int }

// Error is a compile error with a source position.
type Error struct {
	Pos  Pos
	Msg  string
	File string // its path, or "" if there is only a text

	Relic bool // for a warning: that something should not be used anymore
}

func (e *Error) Error() string {
	where := e.File
	if where != "" {
		where += ":"
	}
	return fmt.Sprintf("%s%d:%d: %s", where, e.Pos.Line, e.Pos.Col, e.Msg)
}

// fail aborts compilation; Compile recovers the *Error.
func fail(pos Pos, format string, args ...any) {
	panic(&Error{Pos: pos, Msg: fmt.Sprintf(format, args...)})
}

type tokenKind int

const (
	tEOF tokenKind = iota
	tIdent
	tKeyword
	tNumber
	tString
	tTemplate
	tPunct
)

type token struct {
	kind  tokenKind
	text  string // identifier, keyword or punctuator
	num   float64
	str   []uint16 // strings are UTF-16, as in JavaScript
	parts []templatePart
	pos   Pos
	nl    bool // preceded by a line break (for semicolon insertion)
}

// templatePart is literal text, or the tokens of a ${...} hole if toks != nil.
type templatePart struct {
	str  []uint16
	toks []token
}

func (t token) describe() string {
	switch t.kind {
	case tEOF:
		return "end of file"
	case tNumber:
		return "number"
	case tString, tTemplate:
		return "words"
	}
	return "'" + t.text + "'"
}

var keywords = map[string]bool{}

// renamed lists the JS words that this language spells differently. They stay
// reserved, so that using one gives a helpful error.
var renamed = map[string]string{
	"function": "ritual", "const": "immortal", "return": "give", "true": "yes", "false": "no",
	"string": "words", "boolean": "thuth", "let": "mortal", "var": "mortal", "declare": "summon",
	"export": "reveal", "break": "banish", "while": "chant", "for": "chant", "enum": "glyph",
	"if": "ask", "new": "evoke", "class": "archetype", "essence": "archetype", "call": "evoke", "relic": "archetype", "throw": "doom", "catch": "salvage", "finally": "bury",
}

func init() {
	for old := range renamed {
		keywords[old] = true
	}
	delete(keywords, "string") // type names are ordinary identifiers elsewhere
	delete(keywords, "boolean")
	for _, k := range strings.Fields(`mortal immortal ritual give ask else chant do of banish continue
		yes no reveal summon evoke glyph runes archetype spirit divine sigil sign
		enchantment ward curse unleash doom
		falter falters salvage bury distant coven clash
		this null undefined switch case default try catch throw finally typeof
		in instanceof import async await yield delete void with
		super implements interface package private protected public static eval arguments`) {
		// sign is set aside for events.
		keywords[k] = true
	}
}

// Longest first, so that a prefix never wins over the full operator.
var puncts = []string{
	">>>=",
	"===", "!==", "**=", "<<=", ">>=", ">>>",
	"=>", "|>", ":=", "<>", "==", "!=", "<=", ">=", "&&", "||", "??", "++", "--", "+=", "-=", "*=", "/=", "%=",
	"&=", "|=", "^=", "<<", ">>", "**",
	"{", "}", "(", ")", "[", "]", ";", ",", ".", "<", ">", "+", "-", "*", "/", "%",
	"&", "|", "^", "!", "~", "?", ":", "=", "@", "#",
}

type lexer struct {
	file      int
	src       string
	off       int
	line      int
	lineStart int

	// about the token that is being read, for study.go:
	started bool
	nl      bool
	startAt int
}

func newLexer(src string, file int) *lexer {
	return &lexer{file: file, src: strings.TrimPrefix(src, "\uFEFF"), line: 1}
}

func tokenize(src string, file int) []token {
	lx := newLexer(src, file)
	var toks []token
	for {
		t := lx.next()
		toks = append(toks, t)
		if t.kind == tEOF {
			return toks
		}
	}
}

func (lx *lexer) pos() Pos {
	return Pos{lx.line, utf8.RuneCountInString(lx.src[lx.lineStart:lx.off]) + 1, lx.file}
}

func (lx *lexer) peek() byte { return lx.at(0) }

func (lx *lexer) at(n int) byte {
	if lx.off+n < len(lx.src) {
		return lx.src[lx.off+n]
	}
	return 0
}

func (lx *lexer) newline() {
	lx.off++
	lx.line++
	lx.lineStart = lx.off
}

// skipSpace skips blanks and comments and reports whether it crossed a line break.
func (lx *lexer) skipSpace() bool {
	nl := false
	for lx.off < len(lx.src) {
		c := lx.peek()
		switch {
		case c == '\n':
			nl = true
			lx.newline()
		case c == ' ' || c == '\t' || c == '\r':
			lx.off++
		case c == '/' && lx.at(1) == '/':
			for lx.off < len(lx.src) && lx.peek() != '\n' {
				lx.off++
			}
		case c == '/' && lx.at(1) == '*':
			start := lx.pos()
			lx.off += 2
			for !(lx.peek() == '*' && lx.at(1) == '/') {
				if lx.off >= len(lx.src) {
					fail(start, "this comment never ends: missing */")
				}
				if lx.peek() == '\n' {
					nl = true
					lx.newline()
				} else {
					lx.off++
				}
			}
			lx.off += 2
		default:
			return nl
		}
	}
	return nl
}

func isIdentStart(r rune) bool { return r == '_' || r == '$' || unicode.IsLetter(r) }
func isDigit(c byte) bool      { return c >= '0' && c <= '9' }

func (lx *lexer) next() token {
	nl := lx.skipSpace()
	t := token{pos: lx.pos(), nl: nl}
	lx.started, lx.nl, lx.startAt = true, nl, lx.off
	if lx.off >= len(lx.src) {
		return t
	}
	c := lx.peek()
	r, _ := utf8.DecodeRuneInString(lx.src[lx.off:])
	switch {
	case isIdentStart(r):
		start := lx.off
		for lx.off < len(lx.src) {
			r, n := utf8.DecodeRuneInString(lx.src[lx.off:])
			if !isIdentStart(r) && !unicode.IsDigit(r) {
				break
			}
			lx.off += n
		}
		t.text = lx.src[start:lx.off]
		t.kind = tIdent
		if keywords[t.text] {
			t.kind = tKeyword
			// The parser rejects "call" and "relic", because there is @relic, and fields may have these names.
			if now := renamed[t.text]; now != "" && t.text != "call" && t.text != "relic" && !(t.text == "const" && start > 0 && lx.src[start-1] == '.') { // i32.const
				fail(t.pos, "'%s' is spelled '%s' in ritual", t.text, now)
			}
		}
	case isDigit(c) || c == '.' && isDigit(lx.at(1)):
		t.kind = tNumber
		t.num = lx.number()
	case c == '"' || c == '\'':
		t.kind = tString
		lx.off++
		for lx.peek() != c {
			if lx.off >= len(lx.src) || lx.peek() == '\n' {
				fail(t.pos, "these words never end: missing closing quote")
			}
			t.str = lx.char(t.str)
		}
		lx.off++
	case c == '`':
		t.kind = tTemplate
		lx.template(&t)
	default:
		for _, p := range puncts {
			if strings.HasPrefix(lx.src[lx.off:], p) {
				t.kind, t.text = tPunct, p
				lx.off += len(p)
				return t
			}
		}
		if r < ' ' || r >= 127 && r <= 160 || r >= 0x2000 && r < 0x2070 || r == 0xFEFF { // nobody would see it
			fail(t.pos, "unexpected character U+%04X", r)
		}
		fail(t.pos, "unexpected character '%c'", r)
	}
	return t
}

func (lx *lexer) number() float64 {
	pos, start := lx.pos(), lx.off
	var v float64
	var err error
	base := map[byte]int{'x': 16, 'o': 8, 'b': 2}[lx.at(1)|0x20]
	if lx.peek() == '0' && base != 0 {
		lx.off += 2
		for c := lx.peek(); c == '_' || isDigit(c) || c|0x20 >= 'a' && c|0x20 <= 'z'; c = lx.peek() {
			lx.off++
		}
		var u uint64
		u, err = strconv.ParseUint(strings.ReplaceAll(lx.src[start+2:lx.off], "_", ""), base, 64)
		v = float64(u)
	} else {
		digits := func() {
			for isDigit(lx.peek()) || lx.peek() == '_' {
				lx.off++
			}
		}
		digits()
		if lx.peek() == '.' {
			lx.off++
			digits()
		}
		if lx.peek()|0x20 == 'e' {
			lx.off++
			if lx.peek() == '+' || lx.peek() == '-' {
				lx.off++
			}
			digits()
		}
		v, err = strconv.ParseFloat(strings.ReplaceAll(lx.src[start:lx.off], "_", ""), 64)
		if ne, ok := err.(*strconv.NumError); ok && ne.Err == strconv.ErrRange {
			err = nil // overflows to Infinity, as in JS
		}
	}
	if r, _ := utf8.DecodeRuneInString(lx.src[lx.off:]); err != nil || isIdentStart(r) {
		fail(pos, "malformed number")
	}
	return v
}

// char consumes one (possibly escaped) character of a string or template.
func (lx *lexer) char(out []uint16) []uint16 {
	if lx.peek() != '\\' {
		r, n := utf8.DecodeRuneInString(lx.src[lx.off:])
		if r == '\n' {
			lx.newline()
		} else {
			lx.off += n
		}
		return utf16.AppendRune(out, r)
	}
	pos := lx.pos()
	lx.off++
	c := lx.peek()
	hex := func(n int) uint16 {
		if lx.off+n > len(lx.src) {
			fail(pos, "bad escape sequence")
		}
		v, err := strconv.ParseUint(lx.src[lx.off:lx.off+n], 16, 16)
		if err != nil {
			fail(pos, "bad escape sequence")
		}
		lx.off += n
		return uint16(v)
	}
	switch c {
	case 'x':
		lx.off++
		return append(out, hex(2))
	case 'u':
		lx.off++
		if lx.peek() != '{' {
			return append(out, hex(4))
		}
		end := strings.IndexByte(lx.src[lx.off:], '}')
		if end < 0 {
			fail(pos, "bad escape sequence")
		}
		v, err := strconv.ParseUint(lx.src[lx.off+1:lx.off+end], 16, 32)
		if err != nil || v > unicode.MaxRune {
			fail(pos, "bad escape sequence")
		}
		lx.off += end + 1
		return utf16.AppendRune(out, rune(v))
	case '\n': // line continuation
		lx.newline()
		return out
	case '\r':
		lx.off++
		if lx.peek() == '\n' {
			lx.newline()
		}
		return out
	}
	if i := strings.IndexByte("ntr0bvf", c); i >= 0 && c != 0 {
		lx.off++
		return append(out, uint16("\n\t\r\x00\b\v\f"[i]))
	}
	r, n := utf8.DecodeRuneInString(lx.src[lx.off:])
	if n == 0 {
		fail(pos, "bad escape sequence")
	}
	lx.off += n
	return utf16.AppendRune(out, r)
}

func (lx *lexer) template(t *token) {
	lx.off++
	var str []uint16
	for {
		switch {
		case lx.off >= len(lx.src):
			fail(t.pos, "these words never end: missing closing `")
		case lx.peek() == '`':
			lx.off++
			t.parts = append(t.parts, templatePart{str: str})
			return
		case lx.peek() == '\r' && lx.at(1) == '\n': // JS normalizes CRLF in templates
			lx.off++
		case lx.peek() == '$' && lx.at(1) == '{':
			t.parts = append(t.parts, templatePart{str: str})
			str = nil
			lx.off += 2
			var toks []token
			for depth := 0; ; {
				tk := lx.next()
				if tk.kind == tEOF {
					fail(t.pos, "these words never end: missing closing `")
				}
				if tk.kind == tPunct && tk.text == "{" {
					depth++
				}
				if tk.kind == tPunct && tk.text == "}" {
					if depth == 0 {
						tk.kind = tEOF // terminates the nested token stream
						toks = append(toks, tk)
						break
					}
					depth--
				}
				toks = append(toks, tk)
			}
			t.parts = append(t.parts, templatePart{toks: toks})
		default:
			str = lx.char(str)
		}
	}
}
