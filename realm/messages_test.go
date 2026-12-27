package realm

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ritual/compiler"
)

func add(t *testing.T, r *Realm, name, src string, calls ...string) error {
	t.Helper()
	wasm, err := compiler.Compile(src)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return r.Add(context.Background(), Service{Name: name, Wasm: wasm, Stdout: io.Discard, Calls: calls, MaxMemory: 8 << 20})
}

func ask(r *Realm, to string, req Request) string {
	res, err := r.Send(context.Background(), to, req)
	if err != nil {
		return "error: " + err.Error()
	}
	return strings.TrimSpace(fmt.Sprint(res.Status, " ", res.Type, " ", res.Body))
}

const typed = `
	glyph Phase { New, Full }
	archetype Query { name: words, n, lit: thuth, phase: Phase, tags: words[], ns: number[], phases: Phase[] }
	archetype Item { what: words, n }
	archetype Q { query: Query }  archetype B { body: Item[], type: words }  archetype One { body: Item }
	archetype Words { status, body: words }  archetype Items { status, body: Item[], type: words }
	archetype No { status, body: Item }
	reveal ritual get(r: Q): Words { give evoke Words { status: 200, body: String([r.query]) } }
	reveal ritual post(r: B): Items { r.body.push(evoke Item { what: "more", n: r.body.length }); give evoke Items { status: 201, body: r.body, type: r.type } }
	reveal ritual put(r: One): Words falters No { ask (r.body.n > 1) falter evoke No { status: 409, body: r.body }; give evoke Words { status: 200, body: r.body.what } }
	reveal ritual patch(r: One): Words falters words { falter "secret" }
`

func TestQueries(t *testing.T) {
	r := New()
	defer r.Close()
	if err := add(t, r, "s", typed); err != nil {
		t.Fatal(err)
	}
	for query, answer := range map[string]string{
		"name=M%C3%ADra+x%26y&n=-1.5e1&lit&phase=Full&tags=a,b&tags=&ns=1,2&ns=&ns=+3&phases=New,Full&other=1": `Query { name: "Míra x&y", n: -15, lit: yes, phase: Full, tags: ["a,b", ""], ns: [1, 2, 3], phases: [New, Full] }`,
		"name=&n=0&phase=New":              `Query { name: "", n: 0, lit: no, phase: New, tags: [], ns: [], phases: [] }`,
		"name=&n=0&phase=New&lit=false":    `Query { name: "", n: 0, lit: no, phase: New, tags: [], ns: [], phases: [] }`,
		"":                                 "query: 'name' is missing",
		"name=a":                           "query: 'n' is missing",
		"name=a&name=b":                    "query: 'name' is there twice",
		"name=a&n=":                        "query: n: expected number",
		"name=a&n=1x":                      "query: n: expected number",
		"name=a&n=NaN":                     "query: n: expected number",
		"name=a&n=1e999":                   "query: n: expected number",
		"name=a&n=1&lit=maybe":             "query: lit: expected true or false",
		"name=a&n=1&phase=full":            "query: phase: expected one of the Phase values (New, Full)",
		"name=a&n=1&phase=New&ns=1&ns=2,x": "query: ns[2]: expected number",
		"name=%zz":                         "query: this is not a query",
	} {
		status := "400  "
		if strings.HasPrefix(answer, "Query") {
			status = "200  "
			answer = strings.NewReplacer("lit: yes", "lit: true", "lit: no", "lit: false").Replace(answer)
		}
		want(t, ask(r, "s", Request{Query: query}), status+answer)
	}
}

func TestBodies(t *testing.T) {
	r := New()
	defer r.Close()
	if err := add(t, r, "s", typed); err != nil {
		t.Fatal(err)
	}
	for _, tt := range [][4]string{
		{"POST", "", `[{"what":"a","n":1}]`, `201 application/json [{"what":"a","n":1},{"what":"more","n":1}]`},
		{"POST", "application/problem+json; charset=utf-8", `[]`, `201 application/problem+json; charset=utf-8 [{"what":"more","n":0}]`},
		{"POST", "text/csv", "n,what\n2,\"a,b\"\n", "201 text/csv what,n\n\"a,b\",2\nmore,1"},
		{"POST", "text/csv", "n,what\nx,a\n", "400  body: line 2, n: expected number"},
		{"POST", "", `[{"what":1}]`, "400  body: [0].what: expected words, got a number"},
		{"POST", "", "", "400  body: this is not JSON"},
		{"POST", "application/toml", "a = 1", "415  body: this cannot be read from application/toml"},
		{"POST", "image/png", "", "415  body: this cannot be read from image/png"},
		{"POST", ";;", "[]", "415  body: this cannot be read from ;;"},
		{"POST", "text/csv", "what,n" + strings.Repeat("\n,", 1<<20), "413  body: this is too large"},
		{"PUT", "application/toml", "what = 'x'\nn = 1", "200  x"},
		{"PUT", "application/toml", "what = 'x'\nn = ", "400  body: line 2: this is not a value"},
		{"PUT", "application/x-www-form-urlencoded", "what=a+b&n=1", "200  a b"},
		{"put", "", `{"what":"x","n":2}`, `409 application/json {"what":"x","n":2}`},
		{"PATCH", "", `{"what":"x","n":2}`, "error: 's' failed: Falter: secret"},
		{"DELETE", "", "", "405  this method is not supported"},
		{"HEAD", "", "", "400  query: 'name' is missing"},
		{"$MAIN", "", "", "405  this method is not supported"},
	} {
		if got := ask(r, "s", Request{Method: tt[0], Type: tt[1], Body: tt[2]}); got != tt[3] {
			t.Errorf("%s %s %.50s:\ngot  %.300s\nwant %s", tt[0], tt[1], tt[2], got, tt[3])
		}
	}
	server := httptest.NewServer(r.Handler("s"))
	defer server.Close()
	req, _ := http.NewRequest("DELETE", server.URL, nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	want(t, res.Header.Get("Allow"), "GET, POST, PUT, PATCH")
}

func TestTypedSend(t *testing.T) {
	r := New()
	defer r.Close()
	const sender = `
		archetype Item { what: words, n }  archetype Find { name: words, n, lit: thuth, phase: words, tags: words[] }
		archetype Ask { method: words, query: Find, body: Item[], type: words }  archetype Got { status, body: Item[] }
		summon distant ritual send(to: words, r: Ask): Got falters words
		archetype Req { path: words }  archetype Res { status, body: words }
		reveal ritual serve(r: Req): Res {
			immortal find = evoke Find { name: "a&b=é", n: 0.5, lit: yes, phase: "New", tags: ["x,y", "z"] }
			immortal method = r.path.substring(1)
			immortal got = send("s", evoke Ask { method, query: find, body: [evoke Item { what: "w", n: 1 }], type: method === "POST" ? "text/csv" : "" }) salvage (w) { give evoke Res { status: 500, body: w } }
			give evoke Res { status: got.status, body: String([got.body]) }
		}`
	for name, src := range map[string]string{"s": typed, "a": sender} {
		if err := add(t, r, name, src, "s"); err != nil && name == "a" {
			t.Fatal(err)
		}
	}
	if err := add(t, r, "s2", typed); err != nil {
		t.Fatal(err)
	}
	want(t, ask(r, "a", Request{Path: "/POST"}), `201  Item { what: "w", n: 1 },Item { what: "more", n: 1 }`)
	want(t, ask(r, "a", Request{Path: "/PUT"}), `500  's' answered with status 400: body: expected Item, got an array`)
	want(t, ask(r, "a", Request{Path: "/GET"}), `500  the answer of 's' does not fit: body: this is not JSON`)
}

func TestWrongArchetypes(t *testing.T) {
	r := New()
	defer r.Close()
	const res = "archetype Res { status, body: words } "
	for src, why := range map[string]string{
		res + `archetype Req { url: words } reveal ritual serve(r: Req): Res { give evoke Res { status: 1, body: "" } }`:                                                                                                   "a request has no 'url'",
		res + `archetype Req { path } reveal ritual serve(r: Req): Res { give evoke Res { status: 1, body: "" } }`:                                                                                                         "'path' of a request has to be words, not number",
		res + `archetype Req { query: Q } archetype Q { q: Q[] } reveal ritual get(r: Req): Res { give evoke Res { status: 1, body: "" } }`:                                                                                "the query cannot be Q",
		res + `reveal ritual get(r: words): Res { give evoke Res { status: 1, body: "" } }`:                                                                                                                                "a request has to be an archetype, not words",
		res + `reveal ritual get(): Res { give evoke Res { status: 1, body: "" } }`:                                                                                                                                        "'get' has to take one request",
		`archetype Req { path: words } archetype Res { stats } reveal ritual serve(r: Req): Res { give evoke Res { stats: 1 } }`:                                                                                           "a response has no 'stats'",
		`archetype Req { path: words } archetype Res { body: words } reveal ritual serve(r: Req) { }`:                                                                                                                      "a response has to be an archetype, not void",
		`archetype Req { path: words } archetype Res { status: words } reveal ritual serve(r: Req): Res { give evoke Res { status: "" } }`:                                                                                 "'status' of a response has to be number, not words",
		`archetype Req { path: words } archetype Res { status } summon distant ritual send(a: words, r: words): Res falters words; reveal ritual serve(r: Req): Res { give send("", "") salvage evoke Res { status: 1 } }`: "send: a request has to be an archetype",
	} {
		if err := add(t, r, "s", src, "s"); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%s:\ngot %v, want %s", src, err, why)
		}
	}
}

// TestDeepBody sends what would overflow the stack if it was read carelessly.
func TestDeepBody(t *testing.T) {
	r := New()
	defer r.Close()
	if err := add(t, r, "s", `archetype N { k: N[] }  archetype Req { body: N }  archetype Res { status, body: N }
		reveal ritual post(r: Req): Res { mortal n = r.body; chant (mortal i = 0; i < 20000; i++) n = evoke N { k: [n] }; give evoke Res { status: 200, body: n } }`); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	for body, answer := range map[string]string{
		strings.Repeat(`{"k":[`, 5000) + strings.Repeat("]}", 5000): "nested too deeply",
		strings.Repeat("[", 1e6):                                    "this is not JSON",
		`{"k":[]}`:                                                  "nested too deeply", // the answer
	} {
		if got := ask(r, "s", Request{Method: "POST", Body: body}); !strings.Contains(got, answer) {
			t.Errorf("%.30s: got %.200s", body, got)
		}
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Error("took", took)
	}
}
