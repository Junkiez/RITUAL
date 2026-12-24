package compiler

import (
	"strings"
	"testing"
)

func TestArtifacts(t *testing.T) {
	got := run(t, `immortal a = evoke artifact { name: "a.txt", bytes: [104, 105] };
archetype Box { a: artifact, all: artifact[] }
immortal b = evoke Box { a: a, all: [a, evoke artifact { name: "é.png", type: "image/png", bytes: byte[3] }] };
a.bytes[0] = 72; a.type = "text/plain";
tell(a, b.all.length);
tell(b.all.map(x => x.name), b.a === a, `+"`${[b]}`"+`);
immortal back: artifact = reveal(json, imprint(json, a)) salvage (why) { doom why; };
tell(back.name, back.bytes);`, "")
	want := `a.txt (text/plain, 2 bytes) 2
a.txt,é.png true Box { a: a.txt (text/plain, 2 bytes), all: [a.txt (text/plain, 2 bytes), é.png (image/png, 3 bytes)] }
a.txt 72,105`
	if got != want {
		t.Errorf("got\n%s", got)
	}

	src := `summon ritual twice(a: artifact): artifact;
summon distant ritual later(a: artifact, ms): artifact;
archetype Box { a: artifact, all: artifact[], n }
archetype Node { id, kids: Node[], a: artifact }
reveal ritual loud(a: artifact): artifact { a.bytes.push(33); a.name = a.name + "!"; give a; }
reveal ritual count(b: Box): number { give sum(b.all.map(a => a.bytes.length)) + b.a.bytes.length + (b.all.length > 0 && b.a === b.all[0] ? 100 : 0); }
reveal ritual make(n): Box { immortal a = evoke artifact { name: "m", bytes: byte[n] }; give evoke Box { a: a, all: [a], n: n }; }
reveal ritual wait(a: artifact): artifact { give later(a, 1); }
reveal ritual here(a: artifact): words { give ` + "`${twice(a)}`" + `; }
reveal ritual loop(n: Node): Node { n.id++; give n; }
reveal ritual fails(a: artifact) falters artifact { falter a; }`
	file := `new File(["hi"], "a.txt", { type: "text/plain" })`
	show := `const show = async (f) => [f instanceof File, f.name, f.type, await f.text()];`
	for _, tt := range []struct{ expr, want string }{
		{`(async () => { ` + show + ` return show(await x.loud(` + file + `)); })()`, `[true,"a.txt!","text/plain","hi!"]`},
		{`(async () => { ` + show + ` return show(await x.loud(new Blob(["x"]))); })()`, `[true,"!","","x!"]`},
		{`(async () => { ` + show + ` return show(await x.loud({ name: "p", bytes: [65] })); })()`, `[true,"p!","","A!"]`},
		{`(async () => { ` + show + ` return show(await x.wait(` + file + `)); })()`, `[true,"a.txt","text/plain","hi"]`},
		{`(async () => { const a = ` + file + `; return [await x.count({ a, all: [a, a], n: 1 }), (await Promise.all([1, 2, 3].map(() => x.count({ a, all: [], n: 1 })))).join()]; })()`, `[106,"2,2,2"]`},
		{`(() => { const b = x.make(4); return [b.a === b.all[0], b.a.size, b.n]; })()`, `[true,4,4]`},
		{`x.here(` + file + `)`, `TypeError: a File can only be read by waiting: summon this ritual as distant, or give { name, type, bytes }`},
		{`(async () => { const n = { id: 1, kids: [], a: ` + file + ` }; n.kids.push(n); const r = await x.loop(n); return [r.kids[0] === r, r.id, r.a.size]; })()`, `[true,2,2]`},
		{`x.fails(` + file + `).catch((e) => [e.name, e.message, e.reason instanceof File])`, `["Falter","a.txt (text/plain, 2 bytes)",true]`},
		{`x.loud("text")`, `TypeError: expected an artifact, got text`},
		{`x.loud({ name: "x" })`, `TypeError: this artifact is missing 'bytes'`},
	} {
		// "same" and "later" are in run.mjs.
		if got := run(t, strings.ReplaceAll(src, "twice(", "same("), tt.expr); got != tt.want {
			t.Errorf("%s\ngot  %s\nwant %s", tt.expr, got, tt.want)
		}
	}

	out, err := Build(src, "a.wasm")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"function loud(a: File): Promise<File>;", "function make(n: number): Box;", "all: File[];"} {
		if !strings.Contains(string(out.Types), want) {
			t.Errorf("no %q in\n%s", want, out.Types)
		}
	}
	if strings.Contains(string(out.Types), "interface artifact") {
		t.Error("artifact has an interface")
	}
}
