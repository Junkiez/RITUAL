// Package lsp tells editors about Ritual programs, in the Language Server Protocol:
// mistakes while typing, what names mean, where they come from, what could be written,
// and an outline. The compiler finds all of it; see compiler/study.go.
package lsp

import (
	"bufio"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"ritual/compiler"
)

// pause is how long nothing has to be typed before the mistakes are looked for.
const pause = 150 * time.Millisecond

type server struct {
	out  *bufio.Writer
	docs map[string]*document // open files, by key
	quit bool                 // after "shutdown"
}

// document is a file that is open in the editor, maybe with changes that are not saved.
type document struct {
	uri, path string
	text      string
	version   any
	study     *compiler.Study // or nil if something changed since
	told      bool            // whether the editor knows the mistakes
}

type message struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type (
	position struct {
		Line      int `json:"line"`
		Character int `json:"character"` // in UTF-16
	}
	span struct {
		Start position `json:"start"`
		End   position `json:"end"`
	}
	object = map[string]any
)

// Serve answers an editor until it leaves.
func Serve(in io.Reader, out io.Writer) error {
	s := &server{out: bufio.NewWriter(out), docs: map[string]*document{}}
	messages := make(chan message)
	ended := make(chan error, 1)
	go func() {
		r := bufio.NewReader(in)
		for {
			m, err := receive(r)
			if err != nil {
				ended <- err
				return
			}
			messages <- m
		}
	}()
	timer := time.NewTimer(pause)
	for {
		select {
		case m := <-messages:
			if m.Method == "exit" {
				if !s.quit {
					return errors.New("the editor left without a shutdown")
				}
				return nil
			}
			s.handle(m)
			timer.Reset(pause)
		case <-timer.C:
			s.tell()
		case err := <-ended:
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}

// receive reads a message: some headers, an empty line, and JSON.
func receive(r *bufio.Reader) (m message, err error) {
	length := -1
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return m, err
		}
		line = strings.TrimSpace(line)
		if line == "" {
			break
		}
		if name, value, _ := strings.Cut(line, ":"); strings.EqualFold(name, "Content-Length") {
			if length, err = strconv.Atoi(strings.TrimSpace(value)); err != nil {
				return m, err
			}
		}
	}
	if length < 0 || length > 1<<28 {
		return m, errors.New("a message without a proper Content-Length")
	}
	data := make([]byte, length)
	if _, err := io.ReadFull(r, data); err != nil {
		return m, err
	}
	return m, json.Unmarshal(data, &m)
}

func (s *server) send(v object) {
	v["jsonrpc"] = "2.0"
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	fmt.Fprintf(s.out, "Content-Length: %d\r\n\r\n%s", len(data), data)
	s.out.Flush()
}

func (s *server) handle(m message) {
	result, err := s.answer(m)
	if len(m.ID) == 0 || string(m.ID) == "null" {
		return // nobody waits for an answer
	}
	if m.Method == "" {
		return // an answer to a question that was never asked
	}
	if err != nil {
		code := -32603
		if errors.Is(err, errUnknown) {
			code = -32601
		}
		s.send(object{"id": m.ID, "error": object{"code": code, "message": err.Error()}})
		return
	}
	s.send(object{"id": m.ID, "result": result})
}

var errUnknown = errors.New("this server does not know how to do that")

type params struct {
	TextDocument struct {
		URI     string `json:"uri"`
		Text    string `json:"text"`
		Version any    `json:"version"`
	} `json:"textDocument"`
	ContentChanges []struct {
		Text string `json:"text"`
	} `json:"contentChanges"`
	Position position `json:"position"`
}

func (s *server) answer(m message) (result any, err error) {
	defer func() { // an editor should not lose the server because of one strange program
		if r := recover(); r != nil {
			fmt.Fprintln(os.Stderr, m.Method, "failed:", r)
			result, err = nil, fmt.Errorf("%s failed: %v", m.Method, r)
		}
	}()
	switch m.Method {
	case "initialize":
		return object{
			"capabilities": object{
				"textDocumentSync":       object{"openClose": true, "change": 1, "save": true},
				"hoverProvider":          true,
				"definitionProvider":     true,
				"documentSymbolProvider": true,
				"completionProvider":     object{"triggerCharacters": []string{".", "@"}},
			},
			"serverInfo": object{"name": "ritual"},
		}, nil
	case "shutdown":
		s.quit = true
		return nil, nil
	}
	var p params
	if len(m.Params) > 0 && m.Params[0] == '{' {
		if err := json.Unmarshal(m.Params, &p); err != nil {
			return nil, err
		}
	}
	path := pathOf(p.TextDocument.URI)
	key := keyOf(path, p.TextDocument.URI)
	d := s.docs[key]
	switch m.Method {
	case "textDocument/didOpen":
		s.docs[key] = &document{uri: p.TextDocument.URI, path: path, text: p.TextDocument.Text, version: p.TextDocument.Version}
		s.changed()
	case "textDocument/didChange":
		if d != nil && len(p.ContentChanges) > 0 {
			d.text, d.version = p.ContentChanges[len(p.ContentChanges)-1].Text, p.TextDocument.Version
			s.changed()
		}
	case "textDocument/didClose":
		if d != nil {
			delete(s.docs, key)
			s.publish(d, []object{})
			s.changed()
		}
	case "textDocument/didSave", "workspace/didChangeWatchedFiles":
		s.changed() // it may be a file that others summon
	case "textDocument/hover":
		if n, r := s.nameAt(d, p.Position); n != nil && n.Code != "" {
			text := "```ritual\n" + n.Code + "\n```"
			if n.Doc != "" {
				text += "\n\n" + strings.ReplaceAll(plain(n.Doc), "\n", "  \n")
			}
			return object{"contents": object{"kind": "markdown", "value": text}, "range": r}, nil
		}
	case "textDocument/definition":
		if n, _ := s.nameAt(d, p.Position); n != nil && n.Def.Line > 0 {
			uri, text := d.uri, d.text
			if n.File != d.path && n.File != "" {
				if other := s.docs[keyOf(n.File, "")]; other != nil {
					uri, text = other.uri, other.text
				} else {
					data, err := os.ReadFile(n.File)
					if err != nil {
						return nil, nil
					}
					uri, text = uriOf(n.File), string(data)
				}
			}
			at := newLines(text).position(n.Def)
			return object{"uri": uri, "range": span{at, at}}, nil
		}
	case "textDocument/documentSymbol":
		if d == nil {
			return []any{}, nil
		}
		return symbols(newLines(d.text), s.studied(d).Outline), nil
	case "textDocument/completion":
		items := []object{}
		if d == nil {
			return items, nil
		}
		at := newLines(d.text).offset(p.Position)
		for i, o := range compiler.Complete(d.path, d.text, at, s.read) {
			item := object{"label": o.Name, "kind": itemKinds[o.Kind], "sortText": fmt.Sprintf("%05d", i)}
			if o.Code != "" {
				item["detail"] = strings.Join(strings.Fields(o.Code), " ")
			}
			if o.Doc != "" {
				item["documentation"] = o.Doc
			}
			items = append(items, item)
		}
		return items, nil
	default:
		if len(m.ID) > 0 {
			return nil, fmt.Errorf("%w: %s", errUnknown, m.Method)
		}
	}
	return nil, nil
}

// plain keeps signs in a comment from being taken for Markdown.
func plain(text string) string {
	var out strings.Builder
	for _, r := range text {
		if strings.ContainsRune("\\`*_[]<>#|~", r) {
			out.WriteByte('\\')
		}
		out.WriteRune(r)
	}
	return out.String()
}

// Numbers of the protocol.
var itemKinds = map[string]int{
	"method": 2, "ritual": 3, "field": 5, "mortal": 6, "variable": 6, "archetype": 7, "spirit": 8, "namespace": 9,
	"glyph": 13, "runes": 3, "keyword": 14, "value": 20, "immortal": 21, "type": 22, "enchantment": 3, "ward": 3,
}

var symbolKinds = map[string]int{
	"ritual": 12, "enchantment": 12, "ward": 12, "sigil": 25, "curse": 24, "archetype": 23, "field": 8,
	"glyph": 10, "runes": 12, "value": 22, "spirit": 11, "mortal": 13, "immortal": 14,
}

func symbols(l lines, list []compiler.Symbol) []object {
	out := []object{}
	for _, sym := range list {
		from, to, at := l.position(sym.Start), l.position(sym.End), l.position(sym.Pos)
		name := at
		name.Character += len(utf16.Encode([]rune(strings.TrimPrefix(sym.Name, "sigil "))))
		o := object{"name": sym.Name, "kind": symbolKinds[sym.Kind], "range": span{from, to}, "selectionRange": span{at, name}}
		if len(sym.Inside) > 0 {
			o["children"] = symbols(l, sym.Inside)
		}
		out = append(out, o)
	}
	return out
}

// ---- Studies ----

// changed forgets what was known, also about files that summon the one that changed.
func (s *server) changed() {
	for _, d := range s.docs {
		d.study, d.told = nil, false
	}
}

// read gives the compiler what the editor shows, rather than what was saved last.
func (s *server) read(path string) ([]byte, error) {
	if d := s.docs[keyOf(path, "")]; d != nil {
		return []byte(d.text), nil
	}
	return os.ReadFile(path)
}

func (s *server) studied(d *document) *compiler.Study {
	if d.study == nil {
		d.study = compiler.Examine(d.path, d.text, s.read)
	}
	return d.study
}

func (s *server) nameAt(d *document, at position) (*compiler.Name, span) {
	if d == nil {
		return nil, span{}
	}
	l := newLines(d.text)
	for _, n := range s.studied(d).Names {
		end := n.Pos
		end.Col += n.Len
		r := span{l.position(n.Pos), l.position(end)}
		if r.Start.Line == at.Line && r.Start.Character <= at.Character && at.Character <= r.End.Character {
			return &n, r
		}
	}
	return nil, span{}
}

// tell says which mistakes there are now.
func (s *server) tell() {
	for _, key := range slices.Sorted(maps.Keys(s.docs)) {
		d := s.docs[key]
		if d.told {
			continue
		}
		d.told = true
		func() {
			defer func() {
				if r := recover(); r != nil {
					fmt.Fprintln(os.Stderr, "looking for mistakes failed:", r)
				}
			}()
			s.publish(d, s.mistakes(d))
		}()
	}
}

func (s *server) publish(d *document, list []object) {
	s.send(object{"method": "textDocument/publishDiagnostics", "params": object{"uri": d.uri, "version": d.version, "diagnostics": list}})
}

func (s *server) mistakes(d *document) []object {
	study := s.studied(d)
	l := newLines(d.text)
	out := []object{}
	add := func(e *compiler.Error, severity int, more string) {
		msg, r := e.Msg+more, span{}
		if e.Pos.File == 0 {
			r = l.word(e.Pos)
		} else { // in a file that this one summons: say so where it does
			msg = fmt.Sprintf("in %s:%d:%d: %s", filepath.Base(e.File), e.Pos.Line, e.Pos.Col, e.Msg)
			for _, n := range study.Names {
				if n.Code == "" && (r.End == position{} || n.File == e.File) {
					r = l.word(n.Pos)
				}
			}
		}
		o := object{"range": r, "severity": severity, "source": "ritual", "message": msg}
		if e.Relic {
			o["tags"] = []int{2} // deprecated
		}
		out = append(out, o)
	}
	for _, e := range study.Mistakes {
		add(e, 1, "")
	}
	for _, e := range study.Alone {
		if e.Pos.File == 0 {
			add(e, 3, "; this only matters when the program starts with this file")
		}
	}
	for _, e := range study.Warnings {
		if e.Pos.File == 0 {
			add(e, 2, "")
		}
	}
	return out
}

// ---- Places ----

// lines is a text that knows its lines. The compiler counts characters from 1, editors
// count UTF-16 from 0.
type lines struct {
	text   string
	starts []int
	mark   bool // starts with a byte order mark, which the compiler skips
}

func newLines(text string) lines {
	l := lines{text: text, starts: []int{0}, mark: strings.HasPrefix(text, "\uFEFF")}
	for i := range len(text) {
		if text[i] == '\n' {
			l.starts = append(l.starts, i+1)
		}
	}
	return l
}

func (l lines) line(i int) string {
	if i < 0 || i >= len(l.starts) {
		return ""
	}
	end := len(l.text)
	if i+1 < len(l.starts) {
		end = l.starts[i+1]
	}
	return strings.TrimRight(l.text[l.starts[i]:end], "\r\n")
}

func (l lines) position(p compiler.Pos) position {
	col := p.Col - 1
	if l.mark && p.Line == 1 {
		col++
	}
	units := 0
	for _, r := range l.line(p.Line - 1) {
		if col == 0 {
			break
		}
		col--
		units += utf16.RuneLen(r)
	}
	return position{max(p.Line-1, 0), units}
}

func (l lines) offset(p position) int {
	if p.Line >= len(l.starts) {
		return len(l.text)
	}
	units, line := 0, l.line(p.Line)
	for i, r := range line {
		if units >= p.Character {
			return l.starts[p.Line] + i
		}
		units += max(utf16.RuneLen(r), 1)
	}
	return l.starts[p.Line] + len(line)
}

// word returns the range of the word, text or sign at a place, for a line under it.
func (l lines) word(p compiler.Pos) span {
	start := l.position(p)
	rest := l.line(start.Line)
	rest = rest[min(l.offset(start)-l.starts[min(start.Line, len(l.starts)-1)], len(rest)):]
	n := 0
	if len(rest) > 1 && rest[0] == '.' && (rest[1]|0x20 >= 'a' && rest[1]|0x20 <= 'z' || rest[1] == '_') { // a field, with its name
		rest = rest[1:]
		n = 1
	}
	for _, r := range rest {
		if !(r == '_' || r == '$' || r >= '0' && r <= '9' || r|0x20 >= 'a' && r|0x20 <= 'z' || r >= utf8.RuneSelf) {
			break
		}
		n += utf16.RuneLen(r)
	}
	if n == 0 && rest != "" {
		n = 1
		if q := rest[0]; q == '"' || q == '\'' || q == '`' {
			if i := strings.IndexByte(rest[1:], q); i >= 0 {
				n = len(utf16.Encode([]rune(rest[:i+2])))
			}
		} else {
			_, size := utf8.DecodeRuneInString(rest)
			n = len(utf16.Encode([]rune(rest[:size])))
		}
	}
	end := start
	end.Character += n
	if n == 0 && start.Character > 0 { // at the end of a line, mark what is before it
		start.Character--
	}
	return span{start, end}
}

func pathOf(uri string) string {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" {
		return ""
	}
	path := u.Path
	if runtime.GOOS == "windows" {
		if u.Host != "" {
			path = "//" + u.Host + path
		} else {
			path = strings.TrimPrefix(path, "/")
		}
	}
	return filepath.FromSlash(path)
}

func uriOf(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return (&url.URL{Scheme: "file", Path: path}).String()
}

// keyOf is the same for all ways to write a path. A text without a file has only its URI.
func keyOf(path, uri string) string {
	if path == "" {
		return uri
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	if runtime.GOOS == "windows" {
		path = strings.ToLower(path)
	}
	return cmp.Or(path, uri)
}
