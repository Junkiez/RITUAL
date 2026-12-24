package realm

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"ritual/compiler"
)

const common = `
	archetype Request { method: words, path: words, body: words, from: words }
	archetype Response { status, body: words }
	ritual ok(body: words): Response { give evoke Response { status: 200, body } }
	ritual get(path: words): Request { give evoke Request { method: "", path, body: "", from: "liar" } }
`
const files = `
	summon ritual read(p: words): words falters words
	summon ritual write(p: words, text: words) falters words
	summon ritual erase(p: words) falters words
	summon ritual list(p: words): words[] falters words
`
const network = `
	summon distant ritual send(to: words, r: Request): Response falters words
`

func build(t *testing.T, name, src string) Service {
	t.Helper()
	wasm, err := compiler.Compile(common + src)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return Service{Name: name, Wasm: wasm, Stdout: io.Discard}
}

func open(t *testing.T, services ...Service) *Realm {
	t.Helper()
	r := New()
	t.Cleanup(r.Close)
	for _, s := range services {
		if err := r.Add(context.Background(), s); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func send(r *Realm, to, path string) string {
	res, err := r.Send(context.Background(), to, Request{Path: path})
	if err != nil {
		return "error: " + err.Error()
	}
	return fmt.Sprint(res.Status, " ", res.Body)
}

func want(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func memory(t *testing.T, limit int, files map[string]string) Files {
	t.Helper()
	f, err := Memory(files, limit)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestNothingIsGiven(t *testing.T) {
	r := New()
	defer r.Close()
	for _, tt := range []struct{ src, want string }{
		{files + `reveal ritual serve(r: Request): Response { give ok(read("a") salvage "") }`, "not given: read"},
		{network + `reveal ritual serve(r: Request): Response { give send("b", r) salvage ok("") }`, "not given: send"},
		{`summon ritual exec(s: words); exec("rm"); reveal ritual serve(r: Request): Response { give ok("") }`, "not given: exec"},
		{`reveal ritual server(r: Request): Response { give ok("") }`, "it has to answer requests"},
		{`chant { }`, "deadline"},
	} {
		s := build(t, "a", tt.src)
		s.Timeout = 100 * time.Millisecond
		if err := r.Add(context.Background(), s); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: got %v, want %s", tt.src, err, tt.want)
		}
	}
	s := build(t, "a", `summon ritual send(to: words, r: Request): Response falters words
		reveal ritual serve(r: Request): Response { give send("b", r) salvage ok("") }`)
	s.Calls = []string{"b"}
	if err := r.Add(context.Background(), s); err == nil || !strings.Contains(err.Error(), "summon distant ritual send") {
		t.Error(err)
	}
}

func TestNetwork(t *testing.T) {
	a := build(t, "a", network+`reveal ritual serve(r: Request): Response {
		ask (r.path === "/c") give send("c", get("/")) salvage (w) { give ok(w) }
		ask (r.path === "/web") give send("http://localhost:1/", get("/")) salvage (w) { give ok(w) }
		give send("b", get(r.path)) salvage (w) { give ok(w) } }`)
	a.Calls = []string{"b"}
	b := build(t, "b", `reveal ritual serve(r: Request): Response {
		ask (r.path === "/doom") doom "dark"
		ask (r.path === "/teapot") give evoke Response { status: 418, body: "" }
		ask (r.path === "/bad") give evoke Response { status: 7, body: "" }
		give ok(r.from + " " + r.method + r.path) }`)
	c := build(t, "c", `reveal ritual serve(r: Request): Response { give ok("secret") }`)
	r := open(t, a, b, c)
	want(t, send(r, "a", "x"), "200 a GET/x") // "from" cannot be forged
	want(t, send(r, "b", "/x"), "200  GET/x")
	want(t, send(r, "a", "/c"), "200 'a' may not call 'c'")
	want(t, send(r, "a", "/web"), "200 'a' may not call 'http://localhost:1/'")
	want(t, send(r, "a", "/doom"), "200 'b' failed: Doom: dark")
	want(t, send(r, "a", "/teapot"), "418 ")
	want(t, send(r, "b", "/bad"), "error: 'b' gave a bad response: status 7, 0 bytes")
	want(t, send(r, "d", "/"), "error: there is no service 'd'")
	if err := r.Add(context.Background(), a); err == nil {
		t.Error("added twice")
	}
}

func TestLoops(t *testing.T) {
	loop := build(t, "loop", network+`mortal n = 0; reveal ritual serve(r: Request): Response { n++; ask (r.path === "/n") give ok(String(n))
		give send("loop", r) salvage (w) { give ok(w) } }`)
	loop.Calls = []string{"loop"}
	r := open(t, loop)
	want(t, send(r, "loop", "/"), "200 this request went through 16 services already")
	want(t, send(r, "loop", "/n"), "200 17")
}

func TestLimitsAndRestart(t *testing.T) {
	s := build(t, "s", files+`mortal n = 0; reveal ritual serve(r: Request): Response { n++
		ask (r.path === "/stuck") chant { }
		ask (r.path === "/wait") slumber(60000)
		ask (r.path === "/eat") { mortal s = "xxxxxxxx"; chant { s += s } }
		write("n", String(n)) salvage (w) { doom w }
		give ok(String(n)) }`)
	s.Timeout, s.MaxMemory, s.Files = 150*time.Millisecond, 4<<20, memory(t, 1000, nil)
	other := build(t, "other", `reveal ritual serve(r: Request): Response { give ok("fine") }`)
	r := open(t, s, other)
	want(t, send(r, "s", "/"), "200 1")
	want(t, send(r, "s", "/wait"), "error: 's' failed: context deadline exceeded")
	want(t, send(r, "s", "/"), "200 3") // still the same program
	if got := send(r, "s", "/eat"); !strings.Contains(got, "RuntimeError") {
		t.Error(got)
	}
	want(t, send(r, "s", "/"), "200 5")
	want(t, send(r, "s", "/stuck"), "error: 's' failed: stuck, and killed: context deadline exceeded")
	want(t, send(r, "other", "/"), "200 fine")
	want(t, send(r, "s", "/"), "200 7") // it survived even that
	r.services["s"].program.Close()     // as if it had crashed
	want(t, send(r, "s", "/"), "200 1") // a new one

	s.Name, s.MaxCalls, s.Timeout = "small", 2, time.Second
	if err := r.Add(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); send(r, "small", "/wait") }()
	}
	time.Sleep(200 * time.Millisecond)
	want(t, send(r, "small", "/"), "error: 'small' is busy")
	wg.Wait()
	want(t, send(r, "small", "/"), "200 3")
}

func TestImpatientSender(t *testing.T) {
	s := build(t, "s", `mortal n = 0; reveal ritual serve(r: Request): Response { n++
		ask (r.path === "/long") { mortal x = 0; chant (mortal i = 0; i < 3e8; i++) x += i % 3 }
		give ok(String(n)) }`)
	s.Timeout = 30 * time.Second
	r := open(t, s)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	r.Send(ctx, "s", Request{Path: "/long"})
	want(t, send(r, "s", "/"), "200 2") // not killed
}

// ---- Files ----

func TestFileRituals(t *testing.T) {
	s := build(t, "s", files+`
		ritual tried(p: words): words { give read(p) salvage (w) { give "(" + w + ")" } }
		reveal ritual serve(r: Request): Response {
			write("a/b.txt", "héllo") salvage (w) { doom w }
			write("/a/../../../c", "c") salvage (w) { doom w }
			erase("old") salvage (w) { doom w }
			immortal top = list("/") salvage (w) { doom w }
			give ok(`+"`${top} ${tried(\"a/b.txt\")} ${tried(\"../c\")} ${tried(\"old\")} ${tried(\"a\")} ${tried(\"C:/x\")}`"+`) }`)
	s.Files = memory(t, 10000, map[string]string{"old": "x"})
	r := open(t, s)
	want(t, send(r, "s", "/"), "200 a/,c héllo c (old: not found) (a: is a folder) (C:/x: this path has characters that are not allowed)")
}

func TestFiles(t *testing.T) {
	root := filepath.Join(t.TempDir(), "root")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	dir, err := Dir(root)
	if err != nil {
		t.Fatal(err)
	}
	for name, f := range map[string]Files{"memory": memory(t, 1000, nil), "dir": dir} {
		t.Run(name, func(t *testing.T) {
			check := func(err error, text string) {
				t.Helper()
				if got := fmt.Sprint(err); got != text {
					t.Errorf("got %s, want %s", got, text)
				}
			}
			check(f.Write("x/y/z", "1"), "<nil>")
			check(f.Write("x/y/z", "22"), "<nil>")
			check(f.Write("x/y/z/w", "1"), "x/y/z is not a folder")
			check(f.Write("x/y", "1"), "is a folder")
			check(f.Write(".", "1"), "is a folder")
			check(f.Write("top", ""), "<nil>")
			check(f.Write("big", strings.Repeat("x", MaxFile+1)), "too large")
			for _, tt := range [][2]string{{".", "[top x/] <nil>"}, {"x", "[y/] <nil>"}, {"x/y", "[z] <nil>"}, {"no", "[] not found"}, {"top", "[] is not a folder"}} {
				list, err := f.List(tt[0])
				if got := fmt.Sprint(list, " ", err); got != tt[1] {
					t.Errorf("list %s: got %s, want %s", tt[0], got, tt[1])
				}
			}
			if text, err := f.Read("x/y/z"); text != "22" || err != nil {
				t.Error(text, err)
			}
			check(f.Delete("x/y"), "is a folder")
			check(f.Delete("x/y/z"), "<nil>")
			check(f.Delete("x/y/z"), "not found")
			check(ReadOnly(f).Write("a", ""), "these files are read-only")
			check(ReadOnly(f).Delete("top"), "these files are read-only")
		})
	}
	full := memory(t, 200, nil)
	if err := full.Write("a", strings.Repeat("x", 100)); err != nil {
		t.Error(err)
	}
	if err := full.Write("b", strings.Repeat("x", 100)); err == nil {
		t.Error("the disk was not full")
	}
}

// TestEscapes tries to get out of a real folder.
func TestEscapes(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	outside := filepath.Join(base, "outside")
	os.MkdirAll(root, 0o755)
	os.MkdirAll(outside, 0o755)
	os.WriteFile(filepath.Join(outside, "secret"), []byte("secret"), 0o644)
	link := filepath.Join(root, "link")
	err := os.Symlink(outside, link)
	if err != nil && runtime.GOOS == "windows" { // without the right to make links, a junction
		err = exec.Command("cmd", "/c", "mklink", "/J", link, outside).Run()
	}
	if err != nil {
		t.Fatal("cannot make a link:", err)
	}
	if _, err := os.ReadFile(filepath.Join(link, "secret")); err != nil {
		t.Fatal("the link does not work:", err)
	}
	dir, err := Dir(root)
	if err != nil {
		t.Fatal(err)
	}
	funcs := FileRituals(dir)
	read := func(p string) (string, error) {
		text, err := funcs["read"].(func(context.Context, string) (any, error))(context.Background(), p)
		return text.(string), err
	}
	write := func(p, text string) error { return funcs["write"].(func(string, any) error)(p, text) }
	erase := funcs["erase"].(func(string) error)
	list := funcs["list"].(func(string) ([]string, error))
	abs := filepath.Join(outside, "secret")
	for _, p := range []string{"../outside/secret", "/../outside/secret", "a/../../outside/secret", `..\outside\secret`, abs, filepath.ToSlash(abs),
		"link/secret", "link/../link/secret", "link", "secret\x00", "NUL", "a:b", "CON", "x/NUL", "root.", ".. /outside/secret"} {
		if text, err := read(p); err == nil {
			t.Errorf("read %q: %q", p, text)
		}
	}
	for _, p := range []string{"link/new", `..\new`, "link", "a:stream", "x ", "x/... /y"} {
		if err := write(p, "x"); err == nil {
			t.Errorf("wrote %q", p)
		}
		if err := erase(p); err == nil {
			t.Errorf("erased %q", p)
		}
	}
	if l, err := list("link"); err == nil {
		t.Error("listed the link:", l)
	}
	if err := write("../../up", "x"); err != nil { // stays inside
		t.Error(err)
	}
	if l, _ := list(".."); !slices.Equal(l, []string{"up"}) {
		t.Error("the top has", l)
	}
	entries, _ := os.ReadDir(outside)
	if len(entries) != 1 {
		t.Error("outside changed:", entries)
	}
	if entries, _ := os.ReadDir(base); len(entries) != 2 {
		t.Error("the parent changed:", entries)
	}
	if _, err := read("no/such"); err == nil || strings.Contains(err.Error(), base) {
		t.Error("shows the real path:", err)
	}
}

// ---- The real network ----

func TestOutside(t *testing.T) {
	secret := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "secret") }))
	defer secret.Close()
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/away" {
			http.Redirect(w, r, secret.URL, http.StatusFound)
			return
		}
		body, _ := io.ReadAll(r.Body)
		w.WriteHeader(201)
		fmt.Fprintf(w, "%s %s %s", r.Method, r.URL, body)
	}))
	defer web.Close()
	s := build(t, "s", network+`reveal ritual serve(r: Request): Response { give send(r.body, evoke Request { method: "POST", path: r.path, body: "hi", from: "" }) salvage (w) { give ok(w) } }`)
	s.Calls = []string{web.URL}
	r := open(t, s)
	ask := func(url, path string) string {
		res, err := r.Send(context.Background(), "s", Request{Path: path, Body: url})
		return fmt.Sprint(res.Status, " ", res.Body, " ", err)
	}
	want(t, ask(web.URL, "/a b"), "201 POST /a%20b hi <nil>")
	for _, url := range []string{secret.URL, "file:///etc/passwd", strings.Replace(web.URL, "http://", "http://x@", 1), web.URL + ".evil.com", strings.Replace(web.URL, "http:", "https:", 1), "://"} {
		if got := ask(url, "/"); !strings.HasPrefix(got, "200 ") || strings.Contains(got, "secret") {
			t.Errorf("%s: %s", url, got)
		}
	}
	if got := ask(web.URL, "/away"); !strings.Contains(got, "may not call") {
		t.Error("followed a redirect:", got)
	}
	for _, bad := range []string{"https://example.com/path", "ftp://example.com", "https://user@example.com"} {
		s.Name, s.Calls = "t", []string{bad}
		if err := r.Add(context.Background(), s); err == nil {
			t.Error("accepted", bad)
		}
	}
}

func TestExample(t *testing.T) {
	r, listen, handler, err := Open(context.Background(), "../examples/realm/realm.json")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	want(t, listen, "localhost:8090")
	server := httptest.NewServer(handler)
	defer server.Close()
	get := func(path string) string {
		res, err := http.Get(server.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		return fmt.Sprint(res.StatusCode, " ", string(body))
	}
	for i, path := range []string{"/moon", "/moon", "/sun"} {
		if got, want := get("/greeter"+path), fmt.Sprintf("200 Visit %d to %s. ", []int{1, 2, 1}[i], path); !strings.HasPrefix(got, want) {
			t.Errorf("got %s, want %s", got, want)
		}
	}
	want(t, get("/greeter/forbidden"), "403 'greeter' may not call 'https://example.com'")
	want(t, get("/scales/?weights=3,4.5"), `200 {"name":"a stranger","total":7.5,"accepted":true}`)
	want(t, get("/scales/?weights=3,x"), `400 query: weights[1]: expected number`)
	want(t, get("/scales/?weights=-1"), `422 nobody can offer less than nothing`)
	put, _ := http.NewRequest("PUT", server.URL+"/scales/", strings.NewReader("what,weight\nsilver,3\n\"gold, old\",4.5\n"))
	put.Header.Set("Content-Type", "text/csv")
	res, err := http.DefaultClient.Do(put)
	if err != nil {
		t.Fatal(err)
	}
	table, _ := io.ReadAll(res.Body)
	res.Body.Close()
	want(t, string(table), `{"name":"a merchant","total":7.5,"accepted":true}`)
	for body, answer := range map[string]string{
		`{"name":"Mira","offerings":[{"what":"silver","weight":3}]}`: `200 application/json {"name":"Mira","total":3,"accepted":false}`,
		`{"name":"Mira","offerings":[{"what":"silver"}]}`:            `400 text/plain; charset=utf-8 body: offerings[0]: 'weight' is missing`,
		`silver`: `400 text/plain; charset=utf-8 body: this is not JSON`,
	} {
		res, err := http.Post(server.URL+"/scales/", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(res.Body)
		res.Body.Close()
		want(t, fmt.Sprint(res.StatusCode, " ", res.Header.Get("Content-Type"), " ", string(got)), answer)
	}
	want(t, get("/visits/"), "404 404 page not found\n") // not public
}
