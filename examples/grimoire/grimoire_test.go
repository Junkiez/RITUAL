package grimoire

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ritual/compiler"
	"ritual/host"
	"ritual/realm"
)

// Every program in tests/ that finishes says how many checks have passed, or is doomed.
func TestSuites(t *testing.T) {
	files, _ := filepath.Glob("tests/*.rit")
	helpers := map[string]bool{"check": true, "random": true, "ask": true, "fuzz": true, "speed": true}
	ran := 0
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".rit")
		if helpers[name] {
			continue
		}
		ran++
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			wasm, _, err := compiler.CompileFile(file)
			if err != nil {
				t.Fatal(err)
			}
			var said []string
			p, err := host.Load(context.Background(), wasm, host.Options{Funcs: map[string]any{"tell": func(s string) { said = append(said, s) }}, Stdout: writer(func(s string) { said = append(said, s) })})
			out := strings.Join(said, "\n")
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			p.Close()
			if !strings.Contains(out, " passed, 0 failed") {
				t.Errorf("it never finished:\n%s", out)
			}
		})
	}
	if ran < 14 {
		t.Errorf("only %d suites", ran)
	}
}

type writer func(string)

func (w writer) Write(b []byte) (int, error) { w(string(b)); return len(b), nil }

// brittle files refuse to be written while broken is set.
type brittle struct {
	realm.Files
	broken atomic.Bool
}

func (b *brittle) Write(name, text string) error {
	if b.broken.Load() {
		return errors.New("the disk is full")
	}
	return b.Files.Write(name, text)
}

type client struct {
	t     *testing.T
	realm *realm.Realm
}

func open(t *testing.T, wasm []byte, files realm.Files) client {
	r := realm.New()
	t.Cleanup(r.Close)
	if err := r.Add(context.Background(), realm.Service{Name: "db", Wasm: wasm, Files: files, MaxMemory: 512 << 20, Timeout: time.Minute}); err != nil {
		t.Fatal(err)
	}
	return client{t, r}
}

// ask sends a request, whose answer needs this status and has to contain some words.
func (c client) ask(method, path, kind, body string, status int, want ...string) string {
	c.t.Helper()
	res, err := c.realm.Send(context.Background(), "db", realm.Request{Method: method, Path: path, Type: kind, Body: body})
	if err != nil {
		c.t.Fatal(err)
	}
	for _, w := range want {
		if res.Status != status || !strings.Contains(res.Body, w) {
			c.t.Errorf("%s %s %s: status %d, %.500s\nwant %d, %s", method, path, body, res.Status, res.Body, status, w)
		}
	}
	return res.Body
}

func (c client) sql(body string, status int, want ...string) {
	c.t.Helper()
	c.ask("POST", "/sql", "application/json", body, status, want...)
}

func TestService(t *testing.T) {
	wasm, _, err := compiler.CompileFile("server/service.rit")
	if err != nil {
		t.Fatal(err)
	}
	sample, err := os.ReadFile("data/samples/apothecary.sql")
	if err != nil {
		t.Fatal(err)
	}
	memory, err := realm.Memory(map[string]string{"samples/apothecary.sql": string(sample), "console.html": "<h1>"}, 64<<20)
	if err != nil {
		t.Fatal(err)
	}
	files := &brittle{Files: memory}
	c := open(t, wasm, files)

	c.ask("GET", "/", "", "", 200, "<h1>")
	c.ask("GET", "/schema", "", "", 200, `"tables":[]`, `"views":[]`)
	c.ask("GET", "/samples", "", "", 200, `["apothecary.sql"]`)
	c.ask("POST", "/samples/apothecary.sql", "application/json", "{}", 200, "{}")
	c.ask("POST", "/samples/apothecary.sql", "application/json", "{}", 400, "ingredients")
	c.ask("POST", "/samples/..%2fdb", "application/json", "{}", 400, "no sample")
	c.sql(`{"sql":"SELECT count(*) FROM lines; CHECK DATABASE"}`, 200, `[[4572]]`, `"count":0`)
	c.sql(`{"sql":"SELECT ? + 1, now()","params":[41],"now":1700000000000}`, 200, `[[42,"2023-11-14 22:13:20"]]`)
	c.sql(`{"sql":"SELECT 1 +"}`, 400, `"kind":"Syntax"`)
	c.sql(`{"sql":"BEGIN"}`, 400, "needs a COMMIT")
	c.sql(`{`, 400, "the JSON is wrong")
	c.sql(`[]`, 400, "has to be a JSON object")
	// what a page of somebody else could send without being asked
	c.ask("POST", "/sql", "text/plain", `{"sql":"DROP TABLE lines"}`, 404, "nothing at")

	// A transaction of several requests
	begin := c.ask("POST", "/begin", "application/json", "{}", 200, "session")
	session := `"session":` + strings.TrimSuffix(strings.TrimPrefix(begin, `{"session":`), "}")
	c.sql(`{`+session+`,"sql":"DELETE FROM recipes"}`, 200, `"open":true`, `"count":23`)
	c.sql(`{"sql":"SELECT count(*) FROM recipes"}`, 200, `[[23]]`)
	c.sql(`{"sql":"DELETE FROM recipes"}`, 409, "Busy")
	c.sql(`{`+session+`,"sql":"ROLLBACK"}`, 200, `"open":false`)
	c.sql(`{"sql":"SELECT 1","session":"nobody"}`, 400, "session is over")

	// In and out
	c.ask("PUT", "/import/stars", "text/csv", "name,size\nSirius,1.7\nWega,2.4\n", 200, `"rows":2`)
	c.ask("PUT", "/import/stars", "application/json", `[{"name":"Mira","size":332}]`, 200, `"rows":1`)
	c.ask("GET", "/export/stars.csv", "", "", 200, "name,size\r\nSirius,1.7\r\nWega,2.4\r\nMira,332.0\r\n")
	c.ask("GET", "/export/stars.json", "", "", 200, `{"name": "Mira", "size": 332.0}`)
	c.ask("GET", "/export/stars.txt", "", "", 400, "has to end with")
	c.ask("GET", "/export/nope.csv", "", "", 400, "no table")
	dump := c.ask("GET", "/dump", "", "", 200, "CREATE VIEW costs", "'Mira', 332.0")

	// A change that cannot be written is said to be missing, and is written with the next one.
	files.broken.Store(true)
	c.sql(`{"sql":"INSERT INTO stars VALUES ('Algol', 3)"}`, 500, "could not be written yet: ", "the disk is full")
	if other := open(t, wasm, memory); true {
		other.sql(`{"sql":"SELECT count(*) FROM stars"}`, 200, `[[3]]`)
	}
	files.broken.Store(false)
	c.sql(`{"sql":"INSERT INTO stars VALUES ('Rigel', 78)"}`, 200, `"count":1`)

	// Another program finds the same in the files.
	again := open(t, wasm, memory)
	again.sql(`{"sql":"SELECT count(*) FROM stars; CHECK DATABASE"}`, 200, `[[5]]`, `"count":0`)
	again.sql(`{"sql":"DELETE FROM stars WHERE name IN ('Algol', 'Rigel')"}`, 200, `"count":2`)
	if got := again.ask("GET", "/dump", "", "", 200); got != dump {
		t.Error("the database is not the same after it was opened again")
	}
}
