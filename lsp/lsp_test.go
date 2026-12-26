package lsp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// editor talks to a server like an editor does.
type editor struct {
	t    *testing.T
	in   io.Writer
	msgs chan map[string]any
	id   int
	done chan error
}

func open(t *testing.T) *editor {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	e := &editor{t: t, in: inW, msgs: make(chan map[string]any, 100), done: make(chan error, 1)}
	go func() { e.done <- Serve(inR, outW) }()
	go func() {
		r := bufio.NewReader(outR)
		for {
			var n int
			if _, err := fmt.Fscanf(r, "Content-Length: %d\r\n\r\n", &n); err != nil {
				return
			}
			data := make([]byte, n)
			io.ReadFull(r, data)
			var m map[string]any
			json.Unmarshal(data, &m)
			e.msgs <- m
		}
	}()
	e.ask("initialize", object{"capabilities": object{}})
	e.say("initialized", object{})
	return e
}

func (e *editor) write(m object) {
	m["jsonrpc"] = "2.0"
	data, _ := json.Marshal(m)
	fmt.Fprintf(e.in, "Content-Length: %d\r\n\r\n%s", len(data), data)
}

func (e *editor) say(method string, p any) { e.write(object{"method": method, "params": p}) }

func (e *editor) next(fits func(map[string]any) bool) map[string]any {
	e.t.Helper()
	for {
		select {
		case m := <-e.msgs:
			if fits(m) {
				return m
			}
		case <-time.After(20 * time.Second):
			e.t.Fatal("no answer")
		}
	}
}

func (e *editor) ask(method string, p any) string {
	e.t.Helper()
	e.id++
	e.write(object{"id": e.id, "method": method, "params": p})
	m := e.next(func(m map[string]any) bool { return m["id"] == float64(e.id) })
	if m["error"] != nil {
		return "error: " + m["error"].(map[string]any)["message"].(string)
	}
	data, _ := json.Marshal(m["result"])
	return string(data)
}

func (e *editor) mistakes(uri string) string {
	e.t.Helper()
	m := e.next(func(m map[string]any) bool {
		return m["method"] == "textDocument/publishDiagnostics" && m["params"].(map[string]any)["uri"] == uri
	})
	var out []string
	for _, d := range m["params"].(map[string]any)["diagnostics"].([]any) {
		d := d.(map[string]any)
		r := d["range"].(map[string]any)
		a, b := r["start"].(map[string]any), r["end"].(map[string]any)
		out = append(out, fmt.Sprintf("%v:%v-%v:%v %v %v", a["line"], a["character"], b["line"], b["character"], d["severity"], d["message"]))
	}
	return strings.Join(out, "\n")
}

func (e *editor) at(uri string, line, char int) object {
	return object{"textDocument": object{"uri": uri}, "position": position{line, char}}
}

func TestEditor(t *testing.T) {
	dir := t.TempDir()
	net := filepath.Join(dir, "a net.rit")
	os.WriteFile(net, []byte("// How deep.\nreveal immortal 𝒟epth = 2;\n"), 0o644)
	main, netURI := uriOf(filepath.Join(dir, "main.rit")), uriOf(net)
	if strings.Contains(netURI, " ") {
		t.Fatal(netURI)
	}
	e := open(t)
	text := "summon { 𝒟epth } from \"./a net.rit\"\r\nimmortal s = \"𝒟𝒟\"; tell(𝒟epth, s, nowhere);\r\narchetype P { x }\r\n"
	e.say("textDocument/didOpen", object{"textDocument": object{"uri": main, "languageId": "ritual", "version": 1, "text": text}})
	check := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s:\ngot  %s\nwant %s", what, got, want)
		}
	}
	check("mistakes", e.mistakes(main), "1:37-1:44 1 'nowhere' is not defined")
	check("hover", e.ask("textDocument/hover", e.at(main, 1, 29)),
		`{"contents":{"kind":"markdown","value":"`+"```ritual\\nimmortal 𝒟epth: number\\n```"+`\n\nHow deep."},"range":{"end":{"character":32,"line":1},"start":{"character":26,"line":1}}}`)
	check("nothing there", e.ask("textDocument/hover", e.at(main, 1, 12)), "null")
	check("definition", e.ask("textDocument/definition", e.at(main, 1, 26)),
		`{"range":{"end":{"character":16,"line":1},"start":{"character":16,"line":1}},"uri":"`+netURI+`"}`)
	if got := e.ask("textDocument/completion", e.at(main, 1, 32)); !strings.Contains(got, `"label":"𝒟epth"`) {
		t.Errorf("completion: %s", got)
	}
	if got := e.ask("textDocument/documentSymbol", e.at(main, 0, 0)); !strings.Contains(got, `"name":"P"`) || !strings.Contains(got, `"name":"x"`) {
		t.Errorf("outline: %s", got)
	}

	// What is not saved yet counts, also in a file that another one summons.
	e.say("textDocument/didOpen", object{"textDocument": object{"uri": netURI, "version": 1, "text": "reveal immortal depth = 2;\n"}})
	check("a name is gone", e.mistakes(main), "0:9-0:15 1 "+filepath.Join(dir, "a net.rit")+" has no '𝒟epth'")
	e.say("textDocument/didChange", object{"textDocument": object{"uri": netURI, "version": 2}, "contentChanges": []object{{"text": "reveal immortal 𝒟epth = x;\n"}}})
	check("wrong there", e.mistakes(netURI), "0:25-0:26 1 'x' is not defined")
	check("wrong here", e.mistakes(main), "0:23-0:36 1 in a net.rit:1:25: 'x' is not defined")
	e.say("textDocument/didClose", e.at(netURI, 0, 0))
	check("closed", e.mistakes(netURI), "")
	check("as saved", e.mistakes(main), "1:37-1:44 1 'nowhere' is not defined")
	e.say("textDocument/didChange", object{"textDocument": object{"uri": main, "version": 2}, "contentChanges": []object{{"text": "@relic(\"rest\")\nritual old() { }\nold();"}}})
	check("a relic", e.mistakes(main), "2:0-2:3 2 'old' is a relic: rest")
	e.say("textDocument/didChange", object{"textDocument": object{"uri": main, "version": 3}, "contentChanges": []object{{"text": "archetype P { m }\nimmortal all = [evoke P { m: 1 }];\n@gpu\nchant (immortal p of all) {\n  p.m = 2;\n}"}}})
	check("not for the graphics card", e.mistakes(main), "4:3-4:5 2 'm' holds numbers with 64 bits, but the graphics card only has 32: make it a float or an int, so this chant runs on the processor")
	if got := e.ask("textDocument/hover", e.at(main, 2, 2)); !strings.Contains(got, "@gpu chant") {
		t.Errorf("hover: %s", got)
	}

	e.say("textDocument/didOpen", object{"textDocument": object{"uri": "untitled:1", "version": 1, "text": "tell(1"}})
	check("no file", e.mistakes("untitled:1"), "0:5-0:6 1 expected ')', found end of file")
	if got := e.ask("textDocument/rename", e.at(main, 0, 0)); !strings.HasPrefix(got, "error: this server does not know") {
		t.Error(got)
	}
	e.ask("shutdown", nil)
	e.say("exit", nil)
	if err := <-e.done; err != nil {
		t.Error(err)
	}
}
