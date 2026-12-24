package realm

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"

	"ritual/compiler"
	"ritual/host"
)

const gallery = `
archetype Upload { path: words, body: artifact }
archetype Picture { status, body: artifact }
archetype Get { path: words }
archetype Form { title: words, tags: words[], cover: artifact, more: artifact[] }
archetype Post { body: Form }
archetype Answer { status, body: words }
summon ritual read(p: words): artifact falters words;
summon ritual write(p: words, a: artifact) falters words;
reveal ritual put(r: Upload): Answer {
	write("in/" + r.body.name, r.body) salvage (why) { doom why; };
	give evoke Answer { status: 200, body: ` + "`${r.body}`" + ` };
}
reveal ritual get(r: Get): Picture falters Answer {
	give evoke Picture { status: 200, body: read("in" + r.path) salvage (why) { falter evoke Answer { status: 404, body: why }; } };
}
reveal ritual post(r: Post): Answer {
	immortal f = r.body;
	give evoke Answer { status: 200, body: ` + "`${f.title} ${f.tags.length} ${f.cover} [${f.more.map(m => m.name)}]`" + ` };
}`

func serving(t *testing.T, name, src string, files Files, calls ...string) Service {
	t.Helper()
	wasm, err := compiler.Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	return Service{Name: name, Wasm: wasm, Files: files, Calls: calls, Stdout: io.Discard}
}

func TestArtifacts(t *testing.T) {
	files, _ := Memory(nil, 1<<20)
	r := open(t, serving(t, "gallery", gallery, files))
	server := httptest.NewServer(r.Handler("gallery"))
	defer server.Close()
	do := func(method, path, body string, header map[string]string) (string, http.Header) {
		t.Helper()
		req, _ := http.NewRequest(method, server.URL+path, strings.NewReader(body))
		for k, v := range header {
			req.Header.Set(k, v)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.Status[:3] + " " + string(b), res.Header
	}
	got, _ := do("PUT", "/a/cat.png", "\x89PNG", map[string]string{"Content-Type": "image/png"})
	want(t, got, "200 cat.png (image/png, 4 bytes)")
	got, _ = do("PUT", "/x", "hi", map[string]string{"Content-Disposition": `attachment; filename="..\\..\\ünï.txt"`})
	want(t, got, "200 ünï.txt (unknown type, 2 bytes)")
	got, h := do("GET", "/cat.png", "", nil)
	want(t, got, "200 \x89PNG")
	want(t, h.Get("Content-Type")+" "+h.Get("Content-Disposition"), "image/png inline; filename=cat.png")
	got, h = do("GET", "/%C3%BCn%C3%AF.txt", "", nil)
	want(t, got+" "+nameIn(h.Get("Content-Disposition")), "200 hi ünï.txt")
	got, _ = do("GET", "/none.png", "", nil)
	want(t, got, "404 in/none.png: not found")

	form := func(build func(w *multipart.Writer)) string {
		var b bytes.Buffer
		w := multipart.NewWriter(&b)
		build(w)
		w.Close()
		got, _ := do("POST", "/", b.String(), map[string]string{"Content-Type": w.FormDataContentType()})
		return got
	}
	file := func(w *multipart.Writer, field, name, text string) {
		part, _ := w.CreatePart(textproto.MIMEHeader{"Content-Disposition": {`form-data; name="` + field + `"; filename="` + name + `"`}, "Content-Type": {"text/plain"}})
		io.WriteString(part, text)
	}
	want(t, form(func(w *multipart.Writer) {
		w.WriteField("title", "T")
		w.WriteField("tags", "a")
		w.WriteField("tags", "b")
		file(w, "cover", "c.txt", "123")
		file(w, "more", "d.txt", "")
		file(w, "more", "", "") // what a browser sends if no file was chosen
	}), "200 T 2 c.txt (text/plain, 3 bytes) [d.txt]")
	want(t, form(func(w *multipart.Writer) { w.WriteField("title", "T"); file(w, "cover", "", "") }), "400 body: the file 'cover' is missing")
	want(t, form(func(w *multipart.Writer) { file(w, "cover", "a", "a") }), "400 body: 'title' is missing")
	want(t, form(func(w *multipart.Writer) { file(w, "title", "a", "a"); file(w, "cover", "a", "a") }), "400 body: title: expected words, got a file")
	got, _ = do("POST", "/", "nonsense", map[string]string{"Content-Type": "multipart/form-data; boundary=x"})
	want(t, got, "400 body: this form is damaged")
	got, _ = do("POST", "/", "title=T", map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
	want(t, got[:3], "415")
}

// Between services, a file keeps its name and type.
func TestArtifactsBetweenServices(t *testing.T) {
	files, _ := Memory(map[string]string{"in/a.svg": "<svg/>"}, 1<<20)
	front := `archetype Ask { method: words, path: words, body: artifact }
	archetype Picture { status, body: artifact }
	archetype R { path: words }
	archetype A { status, body: words }
	summon distant ritual send(to: words, r: Ask): Picture falters words;
	reveal ritual serve(r: R): A {
		immortal none = evoke artifact { name: "", bytes: [] };
		immortal p = send("gallery", evoke Ask { method: "GET", path: r.path, body: none }) salvage (why) { give evoke A { status: 502, body: why }; };
		give evoke A { status: 200, body: ` + "`${p.body}`" + ` };
	}`
	r := open(t, serving(t, "gallery", gallery, files), serving(t, "front", front, nil, "gallery"))
	want(t, send(r, "front", "/a.svg"), "200 a.svg (image/svg+xml, 6 bytes)")
	if got := send(r, "front", "/b.svg"); !strings.HasPrefix(got, "502 'gallery' answered with status 404") {
		t.Error(got)
	}
}

func TestArtifactInGo(t *testing.T) {
	wasm, err := compiler.Compile(`reveal ritual f(a: artifact): artifact { a.bytes.push(1); give a; }`)
	if err != nil {
		t.Fatal(err)
	}
	p, err := host.Load(context.Background(), wasm, host.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	v, err := p.Call(context.Background(), "f", host.Artifact{Name: "x"})
	var a host.Artifact
	if err != nil || host.Convert(v, &a) != nil || a.Name != "x" || !bytes.Equal(a.Bytes, []byte{1}) {
		t.Error(v, err)
	}
}

func TestFileName(t *testing.T) {
	for in, name := range map[string]string{"a/b.txt": "b.txt", `C:\x\y.txt`: "y.txt", "..": "", "/": "", "": "", "a\r\nb": "ab", "x/..": ""} {
		want(t, fileName(in), name)
	}
}
