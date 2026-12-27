package compiler

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// hosts declares the functions of testdata/run.mjs that answer later or fail.
const hosts = `
	summon distant ritual later(s: words, ms): words
	summon distant ritual refuse(why: words): words falters words
	summon distant ritual wild(why: words): words falters Trouble
	summon ritual risky(n): number falters words
	glyph Trouble { Lost, Silent }
	ritual slow(s: words, ms): words { console.log("+" + s); slumber(ms); console.log("-" + s); give s }
	ritual lost(s: words, ms): words falters Trouble { bury console.log("bury " + s); slumber(ms); falter Trouble.Lost }
	ritual found(s: words, ms): words falters Trouble { bury console.log("bury " + s); slumber(ms); ask (ms < 0) falter Trouble.Silent; give s }
`

func TestEffects(t *testing.T) {
	tests := []struct{ name, src, expr, want string }{
		// Faltering without waiting.
		{"salvage", `glyph E { Bad, Worse }
			ritual f(n): words falters E { ask (n > 2) falter E.Worse; ask (n > 1) falter E.Bad; give "ok" + n }
			ritual g(n): words falters E { give "<" + f(n) + ">" }
			ritual h(n): words { immortal s = g(n) salvage (why) { ask (why === E.Bad) give "bad"; give "why: " + why }; give s }
			console.log(g(1) salvage "no", g(2) salvage "no", h(0), h(2), h(3))
			console.log([1, 2, 3].length + (f(9) salvage f(8) salvage "x").length)
			f(5) salvage (e) { console.log("caught", e) }
			f(5) salvage console.log("again"); f(1) salvage console.log("not this")`, "",
			"<ok1> no <ok0> bad why: Worse\n4\ncaught Worse\nagain"},
		{"salvage in loops", `ritual f(n): number falters words { ask (n % 2) falter "odd " + n; give n }
			ritual sum(): number { mortal s = 0
				chant (mortal i = 0; ; i++) { s += f(i) salvage { ask (i > 6) banish; continue } }
				give s }
			ritual first(): number { chant { f(1) salvage { banish } } give 5 }
			console.log(sum(), first())`, "", "12 5"},
		{"bury", `ritual f(n): number falters words {
				bury console.log("outer", n)
				bury { console.log("second") }
				chant (mortal i = 0; i < 3; i++) { bury console.log("loop", i); ask (i === n) banish; ask (i === 0) continue; ask (n === 9) falter "nine" }
				ask (n === 5) give n * 2
				console.log("end"); give n }
			ritual inner(): number falters words { bury { f(9) salvage 0; console.log("cleaned") } give f(9) }
			console.log(f(1) salvage 0); console.log(f(5) salvage 0); inner() salvage (why) { console.log(why) }`, "",
			"loop 0\nloop 1\nend\nsecond\nouter 1\n1\nloop 0\nloop 1\nloop 2\nsecond\nouter 5\n10\n" +
				"loop 0\nloop 1\nsecond\nouter 9\nloop 0\nloop 1\nsecond\nouter 9\ncleaned\nnine"},
		{"bury at the top level", `bury console.log("last"); console.log("first")`, "", "first\nlast"},
		{"falter to JavaScript", `archetype Why { code, text: words } reveal ritual f(n): number falters Why { ask (n) falter evoke Why { code: n, text: "t" }; give 1 }`,
			`[x.f(0), (() => { try { x.f(7) } catch (e) { return [e.name, e.message, e.reason] } })(), x.f(0)]`,
			`[1,["Falter","Why { code: 7, text: \"t\" }",{"code":7,"text":"t"}],1]`},
		{"falter from JavaScript", hosts + `console.log(risky(1) salvage -1, risky(5) salvage -1); risky(5) salvage (why) { console.log(why) }`, "", "1 -1\ntoo much"},
		{"wards that falter", `ward small(n) falters words { ask (n > 9) falter "big" } @small reveal ritual f(n): number falters words { give n }
			console.log(f(1) salvage 0, f(10) salvage 0)`, "", "1 0"},
		{"retry at once", `mortal tries = 0; @retry(4) ritual f(): number falters words { tries++; ask (tries < 3) falter "no"; give tries }
			@retry(2) ritual g() falters words { console.log("g"); falter "never" }
			@repeat(3) ritual h() { console.log("h") }
			console.log(f() salvage -1); g() salvage (w) { console.log(w) }; h()`, "", "3\ng\ng\nnever\nh\nh\nh"},

		// Waiting.
		{"wait", hosts + `console.log(later("a", 5) + later("b", 1)); slumber(1); console.log("end")
			reveal ritual f(n): words { give later("x", 1) + n }`, `x.f(2)`, "ab\nend\n\"x2\""},
		{"wait everywhere", hosts + `ritual n(v): number { slumber(0); give v }
			ritual t(v: thuth): thuth { slumber(0); give v }
			archetype P { x, k: words[] }
			reveal ritual f(from): words {
				mortal log = "", i = 0, a = [n(1), 2, n(3)]
				immortal p = evoke P { x: n(4), k: [later("k", 1)] }
				chant (i < n(2)) { i++; ask (i === 1) continue; log += "w" + i }
				do { i--; ask (t(i === 0)) banish; log += "d" } chant (n(1) > 0)
				chant (mortal j = n(0); j < n(4); j += n(1)) { ask (j === 1) continue; ask (j === 3) banish; log += "f" + j }
				chant (immortal x of a) { slumber(0); ask (x === 2) continue; log += "o" + x }
				chant { slumber(0); ask (++i > 2) banish }
				a[n(1)] += n(10); a[n(0)]++; p.x -= n(1); p.k.push(later("z", 0)); p.x *= 2
				log += ` + "`,${a},${p.x + n(1)},${p.k}`" + ` + (t(no) && t(yes)) + (t(yes) || t(no)) + (t(yes) ? n(7) : n(8)) + -n(2) + "abc".substring(n(1)) + Math.max(n(1), n(5))
				ask (t(yes) && n(0) || n(3)) { log += "!" } else log += "?"
				ask (!t(yes)) log += "?"; else { slumber(0); log += "e" }
				give log + from + i }`, `x.f(9)`, `"w2df0f2o1o3,2,12,3,7,k,zfalsetrue7-2bc5!e93"`},
		{"order of evaluation", hosts + `mortal m = 1; ritual bump(): number { m++; slumber(0); give 10 }
			reveal ritual f(): number[] { mortal v = 1; immortal a = m + bump(); v += bump() * v; m += bump(); give [a, v, m] }`, `x.f()`, `[11,11,13]`},
		{"many at once from JavaScript", hosts + `reveal ritual f(n, s: words): words { slumber(10 - n); give s + n }`,
			`Promise.all([1, 2, 3].map((n) => x.f(n, "r")))`, `["r1","r2","r3"]`},
		{"recursion that waits", `reveal ritual fib(n) { ask (n < 2) give n; slumber(0); give fib(n - 1) + fib(n - 2) }`, `x.fib(7)`, `13`},
		{"never really waits", `reveal ritual f(n): number { ask (n > 5) slumber(1); give n }`, `x.f(3)`, `3`},
		{"falter after waiting", hosts + `ritual g(s: words): words falters Trouble { bury console.log("g"); give found(s, 1) + lost(s + "!", 1) }
			console.log(refuse("no") salvage (why) { console.log("why", why); doom "x" })`, "", "why no\nDoom: x"},
		{"salvage after waiting", hosts + `ritual g(s: words): words falters Trouble { bury console.log("g"); give found(s, 1) + lost(s + "!", 1) }
			console.log(g("a") salvage "none"); g("b") salvage (why) { slumber(1); console.log(why) }
			chant (mortal i = 0; i < 3; i++) { immortal s = found("c", i - 1) salvage { slumber(0); continue }; console.log(s, i) }
			wild("Silent") salvage (w) { console.log(w) }`, "", "bury a\nbury a!\ng\nnone\nbury b\nbury b!\ng\nLost\nbury c\nbury c\nc 1\nbury c\nc 2\nSilent"},
		{"rejections", hosts + `reveal ritual f(w: words): words { give wild(w) salvage (why) { give "it is " + why } }
			reveal ritual g(): words { give later("a", 0) }
			reveal ritual h(): words falters Trouble { slumber(0); falter Trouble.Lost }
			reveal ritual d() { slumber(0); doom "dark" }`,
			`Promise.all([x.f("Lost"), x.f("Nope").catch(String), x.h().catch((e) => [e.name, e.reason]), x.d().catch(String), x.g()])`,
			`["it is Lost","Nope",["Falter","Lost"],"Doom: dark","a"]`},
		{"doom while loading", `slumber(1); doom "dark"`, "", "Doom: dark"},
		{"enchantments wait", hosts + `enchantment logged { console.log("in"); immortal r = unleash(); slumber(0); console.log("out"); give r }
			ward ready { slumber(1); console.log("ready") }
			@logged @ready ritual f(s: words): words { give later(s, 1) }  console.log(f("v"))`, "", "in\nready\nout\nv"},
		{"curses see changes after waiting", `mortal n = 0; curse (n > 1) console.log("cursed"); ritual one(): number { slumber(0); give 1 } n += one(); n += one(); console.log("end")`, "", "cursed\nend"},

		// Coven.
		{"coven", hosts + `ritual f(): words {
				immortal tail = "!"
				coven { immortal a = slow("a", 20); mortal b = slow("b" + tail, 5).length; { slumber(10); console.log("mid") } }
				b++
				give a + b }
			console.log(f())`, "", "+a\n+b!\n-b!\nmid\n-a\na3"},
		{"coven of many", hosts + `immortal names = ["a", "b", "c"]
			console.log(coven (immortal s of names) slow(s, 5))
			console.log(coven 2 (immortal s of names) { immortal r = slow(s, 5); give r.length })
			console.log(coven { 1; 2 }, (coven (mortal q: words of []) slow(q, 1)).length)
			coven (immortal s of names) { slumber(1); console.log(s) }`, "",
			"+a\n+b\n+c\n-a\n-b\n-c\na,b,c\n+a\n+b\n-a\n+c\n-b\n-c\n1,1,1\n1,2 0\na\nb\nc"},
		{"coven falters together", hosts + `reveal ritual f(): words falters Trouble {
				bury console.log("f")
				coven { immortal a = found("a", 50); immortal b = lost("b", 5); { bury console.log("block"); slumber(40); console.log("not reached") } }
				give a + b }
			console.log(f() salvage (why) { console.log(why); doom "over" })`, "", "bury b\nbury a\nblock\nf\nLost\nDoom: over"},
		{"clash", hosts + `console.log(clash { slow("tortoise", 30); slow("achilles", 5) })
			console.log(clash { lost("x", 1); found("y", 10); found("z", 60) } salvage "nobody")
			console.log(clash (immortal n of [30, 5, 60]) { bury console.log("over", n); slumber(n); give n })
			console.log(clash { lost("p", 5); lost("q", 1) } salvage "nobody")
			console.log(clash { "now"; slow("never", 5) })`, "",
			"+tortoise\n+achilles\n-achilles\nachilles\nbury x\nbury y\nbury z\ny\nover 5\nover 30\nover 60\n5\nbury q\nbury p\nnobody\nnow"},
		{"cancelling reaches deep", hosts + `ritual deep(n): words { bury console.log("deep", n); ask (n) give deep(n - 1); give coven { slow("s", 250); slow("t", 250) }[0] }
			console.log(clash { deep(2); later("quick", 5) }); slumber(300); console.log("end")`, "",
			"+s\n+t\ndeep 0\ndeep 1\ndeep 2\nquick\nend"},
		{"clash of nobody", `reveal ritual f(): number { give clash (immortal n of []) n }`, `x.f().catch(String)`, `"Doom: nobody came to the clash"`},
		{"timeout", hosts + `@timeout(10, Trouble.Silent) ritual a(ms): words falters Trouble { give found("a" + ms, ms) }
			@timeout(10) ritual b(ms): words falters words { bury console.log("b"); slumber(ms); give "b" + ms }
			@timeout(20, Trouble.Silent) ritual c(): words falters Trouble { give lost("c", 1) }
			@timeout(5) ritual v() falters words { slumber(50) }
			console.log(a(1) salvage "?"); a(50) salvage (w) { console.log(w) }; b(50) salvage (w) { console.log(w) }
			c() salvage (w) { console.log(w) }; v() salvage (w) { console.log("v", w) }`, "",
			"bury a1\na1\nbury a50\nSilent\nb\ntook longer than 10 ms\nbury c\nLost\nv took longer than 5 ms"},
		{"stuck in a loop", `@timeout(20) reveal ritual a() falters words { bury console.log("cleaned"); chant { } }
			@timeout(20) reveal ritual b(): number falters words { mortal i = 0; do { bury i++; ask (i < 0) banish } chant (yes); give i }
			@timeout(20) ritual c(): number falters words { mortal n = 0; chant (immortal x of [1]) { chant (mortal i = 0; i >= 0; i += x) n += i } give n }
			a() salvage (w) { console.log(w) }; b() salvage (w) { console.log(w) }; console.log(c() salvage -1); console.log("alive")`, "",
			"cleaned\ntook longer than 20 ms\ntook longer than 20 ms\n-1\nalive"},
		{"stuck far away", hosts + `ritual deep(n): number falters words { bury console.log("deep", n); ask (n) give deep(n - 1) + 1; chant { } }
			ritual mid(): number { give deep(1) salvage 5 }
			ritual wait(): number { bury { console.log("wait"); chant (mortal i = 0; i < 1000; i++) {} console.log("done") } slumber(1); give mid() }
			@timeout(20) @retry(3) ritual f(): number falters words { bury console.log("f"); immortal r = coven { wait(); { bury console.log("other"); slumber(500); give 1 } }; give r[0] }
			console.log(f() salvage (w) { doom w })`, "", "deep 0\ndeep 1\nwait\ndone\nother\nf\nDoom: took longer than 20 ms"},
		{"endless recursion", `ritual fib(n): number { give n < 2 ? n : fib(n - 1) + fib(n - 2) }
			ritual even(n): thuth { give odd(n) } ritual odd(n): thuth { slumber(0); give even(n) }
			@timeout(30) ritual f() falters words { fib(70) }  f() salvage (w) { console.log(w) }
			@timeout(30) ritual g() falters words { even(1) }  g() salvage (w) { console.log(w) }
			console.log(fib(15))`, "", "took longer than 30 ms\ntook longer than 30 ms\n610"},
		{"stuck after waiting", `@timeout(40) ritual f() falters words { slumber(1); chant { slumber(0); chant (mortal i = 0; ; i++) { bury i = i } } } f() salvage (w) { console.log(w) }
			@timeout(20) ritual g() falters words { chant { ask (no) slumber(1) } } g() salvage (w) { console.log(w) }`, "", "took longer than 40 ms\ntook longer than 20 ms"},
		{"deadlines inside deadlines", `glyph T { In, Out }
			@timeout(20, T.In) ritual a(): number falters T { chant { } }
			@timeout(300, T.Out) ritual b(): number falters T { give a() salvage 7 }
			@timeout(1000, T.In) ritual c(): number falters T { bury console.log("c"); chant { } }
			@timeout(20, T.Out) ritual d(): number falters T { give c() salvage 8 }
			console.log(b() salvage 0); d() salvage (w) { console.log(w) }
			reveal ritual both(): number falters T { coven { immortal x = b(); immortal y = d() salvage 1 }; give x + y }`, "x.both()", "7\nc\nOut\nc\n8"},
		{"not stopped too early", `ritual sum(n): number { mortal s = 0; chant (mortal i = 0; i < n; i++) s += i; give s }
			@timeout(10000) ritual f(): number falters words { give sum(1e6) } console.log(f() salvage -1, sum(10))
			mortal n = 0; curse (n > 0) { chant (mortal i = 0; i < 2e5; i++) { sum(20) } console.log("cursed to the end") }
			@timeout(15) ritual g() falters words { n++; chant { } } g() salvage (w) { console.log(w) }`, "", "499999500000 45\ncursed to the end\ntook longer than 15 ms"},
		{"retry with a pause", `mortal n = 0; @retry(3, 1) @timeout(5) ritual f(): number falters words { n++; slumber(n < 3 ? 40 : 0); give n }
			@repeat(2, 1) ritual g() { console.log("g") }
			console.log(f() salvage -1); g()`, "", "3\ng\ng"},
		{"numbers in text", `chant (immortal s of ["42", " -1.5e3\n", "", ".5", "5.", "+7", "0x1F", "0b101", "0o17", "-0x1", "1_000", "1e999", "-Infinity",
				"inf", "nan", "0x", "12px", "1 2", "1e", ".", "0x1p3", "0x20000000000001", "\u00a03\ufeff", "9007199254740993"]) console.log(Number(s), isNaN(Number(s)))`, "",
			"42 false\n-1500 false\n0 false\n0.5 false\n5 false\n7 false\n31 false\n5 false\n15 false\nNaN true\nNaN true\nInfinity false\n-Infinity false\n" +
				strings.Repeat("NaN true\n", 8) + "9007199254740992 false\n3 false\n9007199254740992 false"},
		{"split", `ritual show(p: words[]) { console.log(p.length, imprint(json, p)) }
			show("a=1&b=2".split("&")); show("".split(",")); show("".split("")); show(",a,".split(",")); show("abc".split("")); show("abc".split("abcd")); show("aaa".split("aa"))
			show("wörd ✨ wörd".split("ö")); mortal parts = "a b".split(" "); parts.push("c"); show(parts); console.log("✨😈".split("").length)`, "",
			"2 [\"a=1\",\"b=2\"]\n1 [\"\"]\n0 []\n3 [\"\",\"a\",\"\"]\n3 [\"a\",\"b\",\"c\"]\n1 [\"abc\"]\n2 [\"\",\"a\"]\n3 [\"w\",\"rd ✨ w\",\"rd\"]\n3 [\"a\",\"b\",\"c\"]\n3"},
		{"to JSON", hosts + `archetype P { name: words, n, lit: thuth, t: Trouble, kids: P[], grid: number[][] }
			immortal k = evoke P { name: "a\"\\\n\t<é>", n: -0, lit: no, t: Trouble.Silent, kids: [], grid: [[1, 2.5], []] }
			console.log(imprint(json, evoke P { name: "", n: 1e21, lit: yes, t: Trouble.Lost, kids: [k, k], grid: [] }))
			console.log(imprint(json, 1 / 0), imprint(json, yes), imprint(json, "x"), imprint(json, Trouble.Lost), imprint(json, [0 / 0, 1e-7]))
			k.kids.push(k); imprint(json, k)`, "",
			`{"name":"","n":1e+21,"lit":true,"t":"Lost","kids":[{"name":"a\"\\\n\t<é>","n":0,"lit":false,"t":"Silent","kids":[],"grid":[[1,2.5],[]]},{"name":"a\"\\\n\t<é>","n":0,"lit":false,"t":"Silent","kids":[],"grid":[[1,2.5],[]]}],"grid":[]}` +
				"\nnull true \"x\" \"Lost\" [null,1e-7]\nTypeError: this archetype contains itself, so it cannot become JSON"},
		{"from JSON", hosts + `archetype P { name: words, n, t: Trouble, kids: P[] }  archetype Odd { toString: words }
			ritual p(s: words): words { immortal x: P = reveal(json, s) salvage (w) { give w }; give String([x]) }
			ritual n(s: words): number falters words { give reveal(json, s) }
			ritual odd(s: words): words falters words { immortal o: Odd = reveal(json, s); give o.toString }
			chant (immortal s of ['{"n":1,"extra":[{}],"name":"\\u00e9","t":"Lost","kids":[{"name":"b","n":2e3,"t":"Silent","kids":[]}]}', "{", "", "{} x", "null", "[]", "3", "{}",
				'{"name":1}', '{"name":null}', '{"name":"","n":"1"}', '{"name":"","n":1,"t":"Won"}', '{"name":"","n":1,"t":0}', '{"name":"","n":1,"t":"Lost","kids":{}}',
				'{"name":"","n":1,"t":"Lost","kids":[{"name":"","n":1,"t":"Lost","kids":[true]}]}', '{"name":"","n":1,"n":2,"t":"Lost","kids":[]}'])
				console.log(p(s))
			console.log(n(" 1e999 ") salvage 0, n("01") salvage -1, n("-0.5e1") salvage 0, odd("{}") salvage (w) { doom w })`, "", strings.Join([]string{
			`P { name: "é", n: 1, t: Lost, kids: [P { name: "b", n: 2000, t: Silent, kids: [] }] }`, "this is not JSON", "this is not JSON", "this is not JSON",
			"expected P, got null", "expected P, got an array", "expected P, got a number", "'name' is missing", "name: expected words, got a number", "name: expected words, got null",
			"n: expected number, got words", "t: expected one of the Trouble values (Lost, Silent)", "t: expected Trouble, got a number", "kids: expected P[], got an archetype",
			"kids[0].kids[0]: expected P, got a thuth", `P { name: "", n: 2, t: Lost, kids: [] }`, "Doom: 'toString' is missing"}, "\n")},
		{"TOML", hosts + `archetype Server { host: words, ports: number[], on: thuth }  archetype Item { name: words, mood: Trouble, tags: Tag[][] }  archetype Tag { t }
			archetype Config { title: words, since: words, n, main: Server, items: Item[], none: Item[] }
			ritual read(s: words): words { immortal c: Config = reveal(toml, s) salvage (w) { give w }; give imprint(toml, c) }
			immortal text = "title = 'A \"b\"'\nsince = 2024-01-31 # a day\nn = 1_000\nnone = []\nextra = {}\nmain = { host = \"h\", ports = [80, 0x1F90], on = true }\n[[items]]\nname = \"é\"\nmood = 'Lost'\ntags = [[{ t = 1 }, { t = nan }], []]\n[[items]]\nname = ''\nmood = 'Silent'\ntags = []"
			console.log(read(text)); console.log(read(read(text)) === read(text))
			chant (immortal s of ["x", "title = 1", "a = 1\na = 2", "[a]\n[a]", "title = \"", "title = 'x'\n\nn = 'y'", "a = {b = 1}\n[a.c]", "a = 08", "\n\na = [1 2]", "a = \"\\q\"", ""]) console.log(read(s))`, "",
			"title = \"A \\\"b\\\"\"\nsince = \"2024-01-31\"\nn = 1000\nnone = []\n\n[main]\nhost = \"h\"\nports = [80, 8080]\non = true\n\n" +
				"[[items]]\nname = \"é\"\nmood = \"Lost\"\ntags = [[{ t = 1 }, { t = nan }], []]\n\n[[items]]\nname = \"\"\nmood = \"Silent\"\ntags = []\n\ntrue\n" +
				"line 1: expected = after the name\ntitle: expected words, got a number\nline 2: 'a' is there twice\nline 2: 'a' is there twice\nline 1: this text is never closed\n" +
				"'since' is missing\nline 2: nothing can be added to 'a' here\nline 1: this is not a value\nline 3: expected , or ]\nline 1: this escape is unknown\n'title' is missing"},
		{"tell", hosts + `archetype Tag { t: words }  archetype P { name: words, n, t: Trouble, tag: Tag, kids: Tag[] }
			enchantment told { tell(evoke Tag { t: "in" }); give unleash() }
			@told ritual make(n): P { give evoke P { name: "Mira", n, t: Trouble.Lost, tag: evoke Tag { t: later("x", 1) }, kids: [evoke Tag { t: "a" }] } }
			@told ritual hush() {}
			immortal p = make(2); tell(p); tell("p is", 1, p.tag, p.tag, "and", yes, p.t, [1, 2]); tell(); tell("words"); hush(); tell(make(1).tag)
			mortal n = 0; ritual quiet() { tell(n) } quiet(); tell(p.kids)`, "",
			"t = \"in\"\nname = \"Mira\"\nn = 2\nt = \"Lost\"\n\n[tag]\nt = \"x\"\n\n[[kids]]\nt = \"a\"\np is 1\nt = \"x\"\nt = \"x\"\nand true Lost 1,2\n\nwords\nt = \"in\"\nt = \"in\"\nt = \"x\"\n0\nTag { t: \"a\" }"},
		{"own tell", `archetype P { x } ritual tell(p: P) { console.log("mine", p.x) } tell(evoke P { x: 1 })`, "", "mine 1"},
		{"writing TOML", `archetype P { a, b, $c: words, kids: P[], q: Q }  archetype Q { z }  immortal p = evoke P { a: 1e20, b: -1 / 0, $c: "\n\u007f\\é", kids: [], q: evoke Q { z: 1 } }
			console.log(imprint(toml, p)); p.kids.push(p); imprint(toml, p)`, "",
			"a = 100000000000000000000.0\nb = -inf\n\"$c\" = \"\\n\\u007f\\\\é\"\nkids = []\n\n[q]\nz = 1\n\nTypeError: this archetype contains itself, so it cannot become TOML"},
		{"CSV", hosts + `archetype Row { name: words, n, ok: thuth, why: Trouble }
			ritual read(s: words): words { immortal rows: Row[] = reveal(csv, s) salvage (w) { give w }; give imprint(csv, rows, ";") }
			immortal top = "why,extra,name,ok,n\n"
			console.log(read("\ufeffwhy,extra,name,ok,n\r\nLost,,\"a \"\"b\"\"; c\nd\",TRUE, 1.5 \r\n\r\nSilent,x,,false,-2e3"))
			chant (immortal s of ["", "name,n,ok\n", top, "n," + top, top + "Lost,,a,true", top + "Lost,,a,true,", top + "Lost,,a,true,x", top + "Lost,,\"\n\n\",true,1\nLost,,b,maybe,2", top + "Won,,a,true,1",
				top + "Lost,a\"b,c,true,1", top + "\"Lost", top + "\"Lost\"x,"]) console.log(read(s))`, "",
			"name;n;ok;why\n\"a \"\"b\"\"; c\nd\";1.5;true;Lost\n;-2000;false;Silent\n\nthe column 'name' is missing\nthe column 'why' is missing\nname;n;ok;why\n\nthe column 'n' is there twice\n" +
				"line 2: expected 5 cells, got 4\nline 2, n: expected number\nline 2, n: expected number\nline 5, ok: expected true or false\nline 2, why: expected one of the Trouble values (Lost, Silent)\n" +
				"line 2: a cell with quotes in it must be in quotes itself\nline 2: this quote is never closed\nline 2: expected the end of the cell after the quote"},
		{"CSV rows", `immortal rows: words[][] = reveal(csv, "a\tb\n\" c\"\n\"\"\nd\t", "\t") salvage (w) { doom w }; console.log(imprint(json, rows), imprint(json, imprint(csv, rows)))
			ritual back(r: words[][]): words[][] falters words { give reveal(csv, imprint(csv, r, "|"), "|") }
			console.log(imprint(json, back([["|", "\"", "\n", "\r", "", " x "], [""], ["\ufeff"]]) salvage []))
			immortal grid: number[][] = reveal(csv, "1,2\n3,NaN") salvage (w) { doom w }; console.log(imprint(json, grid), imprint(csv, [[yes]]) + "."); immortal bad: number[][] = reveal(csv, "1,2\n3,") salvage (w) { doom w }`, "",
			`[["a","b"],[" c"],[""],["d",""]] "a,b\n\" c\"\n\"\"\nd,\n"` + "\n" + `[["|","\"","\n","\r",""," x "],[""],["` + "\ufeff" + `"]]` + "\n[[1,2],[3,null]] true\n.\nDoom: line 2, cell 2: expected number"},
		{"JSON of all types", hosts + `ritual f(): words falters words {
				immortal a: number[][] = reveal(json, "[[1],[],[2,3]]"); a[1].push(9); immortal b: thuth = reveal(json, "true"); immortal c: words = reveal(json, '"q"')
				immortal d: Trouble = reveal(json, '"Silent"'); immortal e: words[] = reveal(json, "[]"); mortal g: number = reveal(json, later("4", 1)); g++; bury console.log("bury")
				give imprint(json, a) + b + c + d + e.length + g }
			console.log(f() salvage (w) { doom w })
			ritual deep(n): words { mortal s = ""; chant (mortal i = 0; i < n; i++) s += "["; chant (mortal i = 0; i < n; i++) s += "]"; give s }
			archetype R { r: R[] } ritual nest(n): words { mortal s = '{"r":[]}'; chant (mortal i = 0; i < n; i++) s = '{"r":[' + s + "]}"; immortal r: R = reveal(json, s) salvage (w) { give w }; give String(r.r.length) }
			console.log(nest(400), nest(600)); immortal x: number[] = reveal(json, deep(3)) salvage (w) { doom w }`, "",
			"bury\n[[1],[9],[2,3]]trueqSilent05\n1 this is nested too deeply\nDoom: [0]: expected number, got an array"},
		{"formats are only names in their place", `immortal json = [1, 2]; mortal csv = "3"; immortal n: number[] = reveal(json, "[4]") salvage []
			tell(imprint(json, json), n, json |> imprint(json), [["a", csv]] |> imprint(csv, ";") |> (s => s.length))
			reveal(json, csv) |> show salvage (w) { tell(w) }
			ritual show(x: number) { tell(x + 1) }
			ritual back(s: words): number[] falters words { give s |> reveal(json) }
			tell(back("[5,6]") salvage []); immortal toml = "t"; tell(toml)`, "",
			"[1,2] 4 [1,2] 4\n4\n5,6\nt"},
		{"an imprint of one's own", `ritual imprint(x: number): number { give x + 1 }
			tell(imprint(1), 2 |> imprint)`, "", "2 3"},
		{"a curse on JSON", `archetype P { x } immortal p = evoke P { x: 1 }; curse (imprint(json, p) === '{"x":2}') console.log("two"); p.x++`, "", "two"},
		{"arms work on copies", hosts + `mortal shared = 0
			ritual f(p): number { mortal sum = 0
				chant (mortal i = 0; i < 3; i++) { immortal r = coven (immortal q of [1, 2]) { slumber(q); shared += q; give i * 10 + q + p }; sum += r[0] + r[1] }
				give sum }
			console.log(f(100), shared)`, "", "669 9"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := run(t, tt.src, tt.expr); got != tt.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, tt.want)
			}
		})
	}
}

// The test host frees memory after every call, so that everything moves.
func TestMemory(t *testing.T) {
	const tree = `
		archetype Node { name: words, kids: Node[], weight }
		ritual node(name: words): Node { give evoke Node { name, kids: [], weight: name.length } }
	`
	// ¤ stands for a backtick.
	tests := []struct{ name, src, expr, want string }{
		{"stays flat", tree + `mortal keep = node("root")
			reveal ritual f(n): number { mortal s = ""; chant (mortal i = 0; i < n; i++) { s += "x"; keep = node(s); keep.kids.push(node("kid" + i)) } give keep.weight + keep.kids[0].name.length }`,
			"(() => { let r; for (let i = 0; i < 2000; i++) r = x.f(300); return [r, size() < 3e6] })()", "[306,true]"},
		{"waiting stays flat", hosts + `reveal ritual tick(n): words { mortal s = ""; chant (n-- > 0) { s = later("ab" + n, 0) + s.length; coven { later(s, 1); { slumber(0) } } } give s }`,
			"Promise.all(Array.from({ length: 60 }, () => x.tick(12))).then((all) => { const before = size(); return Promise.all(Array.from({ length: 60 }, () => x.tick(12))).then((more) => [all[59], more[0], size() === before]) })", `["ab04","ab04",true]`},
		{"identity and cycles", tree + `immortal a = node("a"), all = [a, node("b"), a], empty: Node[] = []
			a.kids.push(a); a.kids.push(all[1]); all[1].kids.push(a)
			mortal text = "te" + "xt", same = text
			reveal ritual f(): words { a.name += "!"; all[2].weight++; empty.push(node("e" + empty.length)); text += "."
				give ¤${all[0] === a} ${all[2] === a.kids[0]} ${a.kids[1] === all[1]} ${all[1].kids[0].kids[0].name} ${a.weight} ${empty.length}${empty[0].name} ${text}${same}¤ }`,
			"[x.f(), x.f(), x.f()][2]", `"true true true a!!! 4 3e0 text...text"`},
		{"deep and wide", tree + `mortal top = node("0"); immortal many: words[] = []
			reveal ritual grow(n) { chant (mortal i = 1; i <= n; i++) { immortal next = node(¤${i}¤); next.kids.push(top); top = next; many.push("m" + i) } }
			reveal ritual count(): words { mortal n = 0, at = top; chant (at.kids.length) { at = at.kids[0]; n++ } give at.name + "/" + n + many[n - 1] }`,
			"(x.grow(200000), x.grow(5), x.count())", `"0/200005m5"`},
		{"arrays shrink and grow", `immortal q: words[] = []
			reveal ritual f(n): words { chant (mortal i = 0; i < n; i++) q.push("q" + i); chant (q.length > 3) q.pop(); give ¤${q}¤ }`,
			"[x.f(100), x.f(0), x.f(5), x.f(50)]", `["q0,q1,q2","q0,q1,q2","q0,q1,q2","q0,q1,q2"]`},
		{"numbers are not pointers", `mortal big = 70000, text = "a" + 1; immortal list = [70000, 1e9, 5e-324]; glyph R { A, B } mortal r = R.B
			reveal ritual f(): words { give text + big + list + r }`, "[x.f(), x.f()][1]", `"a17000070000,1000000000,5e-324B"`},
		{"waiting keeps what it needs", tree + hosts + `mortal shared = node("shared")
			ritual slowly(n: Node, s: words[]): Node { slumber(2); s.push(n.name); immortal inner = node(later(n.name, 1)); inner.kids = [n, shared]; slumber(1); give inner }
			reveal ritual f(id): words { immortal mine = [¤x${id}¤], n = node("n" + id)
				immortal r = coven (immortal k of [n, shared]) slowly(k, mine)
				shared.weight++
				give ¤${mine} ${r[0].kids[0] === n} ${r[1].kids[1] === shared} ${r[0].name}${r[1].name}¤ }
			reveal ritual noise(): number { give node("noise").weight }`,
			"(() => { const t = setInterval(() => x.noise(), 0); return Promise.all([1, 2, 3].map((i) => x.f(i))).finally(() => clearInterval(t)) })()",
			`["x1,n1,shared true true n1shared","x2,n2,shared true true n2shared","x3,n3,shared true true n3shared"]`},
		{"late answers", hosts + `reveal ritual f(n): words { immortal w = clash { later("slow" + n, 30); refuse("no") salvage later("quick" + n, 1) }; slumber(n * 20); give w }
			reveal ritual g(): words { immortal parts = ["a" + 1, "b" + 2]; slumber(60); give parts[0] + parts[1] }
			reveal ritual h() { later("h", 10); doom "h" }`,
			"Promise.all([x.f(1), x.g(), x.f(2), x.h().catch(String), x.f(3)])", `["quick1","a1b2","quick2","Doom: h","quick3"]`},
		{"reasons survive", tree + `archetype Why { text: words, node: Node } reveal ritual f(): number falters Why { immortal t = "t" + 1; slumber(1); falter evoke Why { text: t, node: node("in") } }
			reveal ritual g(): words { ask (f() salvage (w) { slumber(1); give w.text + w.node.name }) give "?"; give "!" }`,
			"Promise.all([x.g(), x.f().catch((e) => e.reason.node.name), x.g()])", `["t1in","in","t1in"]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := run(t, strings.ReplaceAll(tt.src, "¤", "`"), tt.expr); got != tt.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, tt.want)
			}
		})
	}
}

// TestTurns has loops that only end if timers fire while they run.
func TestTurns(t *testing.T) {
	const clock = `mortal ticks = 0, stop = no
		ritual clock() { bury console.log("clock ends"); chant (!stop) { slumber(12); ticks++ } }
		ritual until(n): number { chant (ticks < n) {} give n }
		`
	tests := []struct{ name, src, want string }{
		{"a loop", clock + `coven { clock(); { console.log(until(3)); stop = yes } }; console.log("end")`, "3\nclock ends\nend"},
		{"a loop after waiting", clock + `coven { clock(); { slumber(1); console.log(until(2)); slumber(1); console.log(until(4)); stop = yes } }; console.log("end")`, "2\n4\nclock ends\nend"},
		{"recursion", clock + `ritual deep(n): number { give ticks > 2 || n > 60 ? n : deep(n + 1) + deep(n + 2) }
			coven { clock(); { console.log(deep(0) > 0); stop = yes } }`, "true\nclock ends"},
		{"for each", clock + `immortal list = [1]; coven { clock(); { chant (immortal x of list) ask (ticks < 3) list.push(x); console.log(ticks); stop = yes } }`, "3\nclock ends"},
		{"curses", clock + `curse (ticks === 2) { console.log("two") } curse (stop) { console.log("stopped", until(4)) }
			coven { clock(); { until(3); stop = yes; console.log("on") } }`, "two\nclock ends\nstopped 4\non"},
		{"a sibling ends meanwhile", `mortal flag = no
			ritual quick(ms): words { bury { flag = yes }; slumber(ms); give "quick" }
			ritual busy(before, after): words { slumber(before); chant (!flag) {} slumber(after); give "busy" }
			coven { immortal a = busy(1, 1); immortal b = quick(20) }; console.log(a, b); flag = no
			coven { immortal c = quick(20); immortal d = { slumber(1); chant (!flag) {} give "plain" } }; console.log(c, d)`, "busy quick\nquick plain"},
		{"the winner is noticed at the next wait", `mortal flag = no
			ritual busy(): words { bury console.log("bury"); slumber(1); chant (!flag) {} console.log("free"); slumber(1500); give "busy" }
			console.log(clash { busy(); { slumber(20); flag = yes; give "quick" } })
			flag = no; console.log(clash { { slumber(20); flag = yes; give "quick" }; { chant (!flag) {} give coven { busy() }[0] } })`,
			"free\nbury\nquick\nbury\nquick"},
		{"deep parents look again", `mortal flag = no
			ritual busy(): words { bury console.log("bury"); slumber(1); chant (!flag) {} slumber(1500); give "busy" }
			ritual outer(): words { bury console.log("outer"); give coven { coven { busy() }[0] }[0] }
			console.log(clash { outer(); { slumber(20); flag = yes; give "quick" } })`, "bury\nouter\nquick"},
		{"falter meanwhile", `mortal flag = no
			ritual bad(): words falters words { bury { flag = yes }; slumber(20); falter "bad" }
			ritual busy(): words { bury console.log("bury"); slumber(1); chant (!flag) {} slumber(1500); give "busy" }
			ritual both(): words falters words { coven { busy(); bad() }; give "both" }
			console.log(both() salvage (w) { doom w })`, "bury\nDoom: bad"},
		{"doom ends the loop", `coven { { slumber(20); doom "over" }; { bury console.log("no"); chant {} } }`, "Doom: over"},
		{"cleanup makes room", clock + `ritual f() { bury { until(ticks + 2); console.log("cleaned") } slumber(1500) }
			coven { clock(); { clash { f(); slumber(5) }; console.log("next"); stop = yes } }`, "cleaned\nnext\nclock ends"},
		{"timeouts", clock + ` @timeout(200) ritual f() falters words { bury console.log("bury", ticks > 0); chant {} }
			@timeout(200) ritual g() falters words { bury console.log("bury"); slumber(1); chant {} }
			coven { clock(); { f() salvage (w) { console.log(w) }; g() salvage (w) { console.log(w) }; stop = yes } }`,
			"bury true\ntook longer than 200 ms\nbury\ntook longer than 200 ms\nclock ends"},
		{"timers on top of each other", `mortal n = 0
			ritual level(k) { slumber(k * 12); n++; immortal mine = n; chant (n < 6) {} console.log("level", mine) }
			coven { level(1); level(2); level(3); level(4); level(5); level(6) }`, "level 6\nlevel 5\nlevel 4\nlevel 3\nlevel 2\nlevel 1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := run(t, tt.src, ""); got != tt.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, tt.want)
			}
		})
	}
}

// TestTurnsStress mixes waiting and calculating at random. Every ritual must end
// once, clean up once and give the right result, whatever cuts into what.
func TestTurnsStress(t *testing.T) {
	const src = `mortal began = 0, ended = 0, seed = SEED
		ritual roll(n): number { seed = (seed * 48271) % 2147483647; give seed % n }
		ritual burn(n): number { mortal x = 0; chant (mortal i = 0; i < n; i++) x += i % 3; give x > -1 ? 0 : 1 }
		ritual node(depth, id): number falters words {
			began++; bury { ended++; ask (roll(4) === 0) burn(3e5) }
			mortal sum = id
			chant (mortal i = 0; i < 2; i++) {
				ask (roll(2) === 0) slumber(roll(30)); sum += burn(roll(8) * 4e5)
				ask (depth > 0) {
					immortal kind = roll(4)
					ask (kind === 0) { immortal r = coven (immortal k of [1, 2, 3]) node(depth - 1, k); sum += r[0] + r[1] + r[2] - 6 }
					else ask (kind === 1) { immortal w = clash (immortal k of [5, 5, 5]) node(depth - 1, k); sum += w - 5 }
					else ask (kind === 2) { sum += (coven { lose(depth - 1); node(depth - 1, 1) }.length salvage 2) - 2 }
					else sum += node(depth - 1, 4) - 4
				}
			}
			give sum
		}
		ritual lose(depth): number falters words { node(depth, 0); slumber(roll(20)); falter "lost" }
		immortal all = (coven (immortal k of [1, 2, 3, 4, 5, 6]) node(2, k)) salvage []
		console.log(all, began === ended, began > 20)`
	for seed := range 6 {
		t.Run(strconv.Itoa(seed), func(t *testing.T) {
			t.Parallel()
			if got := run(t, strings.Replace(src, "SEED", strconv.Itoa(seed*7919+1), 1), ""); got != "1,2,3,4,5,6 true true" {
				t.Error("got", got)
			}
		})
	}
}

func TestEffectErrors(t *testing.T) {
	tests := []struct{ src, want string }{
		{`f()`, "1:1: 'f' may falter with words: add salvage"},
		{`ritual g() { f() }`, "add salvage, or let the ritual falter too: ritual g(...) falters words"},
		{`ritual g() falters number { f() }`, "but ritual 'g' falters with number: add salvage"},
		{`ritual g() { falter "x" }`, "ritual 'g' has to say that it falters: ritual g(...) falters words"},
		{`ritual g() falters words { falter 1 }`, "ritual 'g' falters with words, not number"},
		{`falter "x"`, "only a ritual can falter; use doom here"},
		{`ritual g() falters words { falter }`, "falter needs a reason"},
		{`mortal x = 1 salvage 2`, "nothing here can falter"},
		{`mortal x = v() salvage "a"`, "must have the same type, got number and words"},
		{`immortal x = reveal(json, "1")`, "say what this should become"},
		{`reveal(json, "1")`, "say what this should become"},
		{`immortal x: number = reveal(json, "1")`, "reveal(json) may falter with words: add salvage"},
		{`ritual parsed(): number { immortal x: number = reveal(json, "1"); give x }`, "falters words"},
		{`immortal x: number = reveal(json, 1) salvage 2`, "expected words, got number"},
		{`imprint()`, "imprint needs a format: imprint(json, value), or toml, csv or safetensors"},
		{`imprint([1])`, "imprint needs a format"},
		{`immortal json = 1; imprint(json)`, "imprint takes one value after the format: imprint(json, value)"},
		{`imprint(json, 1, 2)`, "imprint takes one value after the format: imprint(json, value)"},
		{`imprint(csv, [["a"]], ",", 1)`, "imprint takes one value after the format: imprint(csv, value)"},
		{`immortal x: number = reveal(xml, "") salvage 1`, "reveal needs a format: reveal(json, text)"},
		{`immortal x: number = reveal(json) salvage 1`, "reveal takes one text after the format: reveal(json, text)"},
		{`immortal x: number = "1" |> reveal() salvage 1`, "reveal needs a format"},
		{`JSON.stringify(1)`, "'JSON.stringify' is spelled 'imprint(json, ...)' in ritual"},
		{`JSON.imprint(1)`, "'JSON.imprint' is spelled 'imprint(json, ...)' in ritual"},
		{`CSV.parse("")`, "'CSV.parse' is spelled 'reveal(csv, ...)' in ritual"},
		{`Safetensors.pack(1)`, "'Safetensors.pack' is spelled 'imprint(safetensors, ...)' in ritual"},
		{`JSON.eat("")`, "JSON.eat is not supported; there are imprint(json, value) and reveal(json, text)"},
		{`reveal immortal x = 1; @a reveal(json, "1")`, "only a ritual or an archetype can be enchanted"},
		{`immortal f = reveal`, "'reveal' is not allowed here"},
		{`imprint(toml, [1])`, "TOML always holds an archetype, not number[]"},
		{`immortal x: words = reveal(toml, "") salvage ""`, "TOML always holds an archetype, not words"},
		{`immortal x: words = reveal(csv, "") salvage ""`, "CSV holds an array of archetypes, or rows such as words[][], not words"},
		{`immortal x: words[] = reveal(csv, "") salvage []`, "not words[]"},
		{`archetype P1 { k: number[] } imprint(csv, [evoke P1 { k: [] }])`, "'k' does not fit in a cell of CSV: it is number[]"},
		{`immortal s = ","; imprint(csv, [["a"]], s)`, "the separator must be one of"},
		{`imprint(csv, [["a"]], "ab")`, "the separator must be one of"},
		{`immortal x: words[][] = reveal(csv, "")`, "reveal(csv) may falter with words: add salvage"},
		{`TOML.eat("")`, "TOML.eat is not supported"},
		{`archetype CSV { x }`, "an archetype cannot be named 'CSV'"},
		{`ritual mute() {} tell(mute())`, "gives nothing back"},
		{`mortal x = tell(1)`, "gives nothing back"},
		{`Number(1)`, "expected words, got number"},
		{`isNaN("a")`, "expected number, got words"},
		{`"a".split()`, "expected 1, got 0"},
		{`archetype JSON { x }`, "an archetype cannot be named 'JSON'"},
		{`mortal x = v() salvage { console.log("a") }`, "a value is needed here"},
		{`{ f() } salvage 2`, "'salvage' is not allowed here"},
		{`ritual h(): number falters number { falter 1 } mortal x = (h() + v()) salvage (w) { doom w }`, "falter with different types"},
		{`mortal n = 0; curse (n) f()`, "'f' may falter with words: add salvage"},
		{`mortal n = 0; curse (v() > n) {}`, "may falter with words: add salvage"},
		{`mortal n = 0; curse (n) { slumber(1) }`, "a curse cannot wait"},
		{`ritual w() { slumber(1) } mortal n = 0; curse (n) w()`, "a curse cannot wait"},
		{`{ bury slumber(1) }`, "bury cannot wait"},
		{`{ bury f() }`, "may falter inside 'bury'"},
		{`ritual g() { bury { give } }`, "bury cannot give"},
		{`chant { bury banish }`, "outside of a chant"},
		{`ask (yes) bury v()`, "bury belongs in a block"},
		{`coven {}`, "a coven needs at least one arm"},
		{`clash { immortal a = 1 }`, "a clash has only one winner"},
		{`clash { 1; "a" }`, "the arms of a clash must give the same type, got number and words"},
		{`mortal x = coven { immortal a = 1 }`, "is a statement, not a value"},
		{`{ mortal n = 1; coven { { n = 2 } } }`, "an arm works with its own copy of 'n' and cannot change it"},
		{`{ immortal n = 1; coven { { n = 2 } } }`, "it is immortal"},
		{`coven { { ask (yes) give 1 } }`, "this arm must give number on every path"},
		{`coven { { ask (yes) give 1; give "a" } }`, "this arm gives both number and words"},
		{`coven { f() }`, "this coven may falter with words: add salvage"},
		{`ritual h() falters number { falter 1 } coven { f(); h() }`, "must falter with the same type, got words and number"},
		{`coven (immortal x of 5) x`, "needs an array to go over"},
		{`await v()`, "'await' is not needed"},
		{`try { }`, "there is no 'try'"},
		{`@retry(2) ritual g() {}`, "nothing here can falter, so there is nothing to salvage (in enchantment 'retry' on ritual 'g')"},
		{`@retry ritual g() falters words { f() }`, "enchantment 'retry' needs 1 or 2 values, got 0"},
		{"\n" + `@timeout(5, "x") ritual g() {}`, "2:1: enchantment 'timeout' needs a ritual that falters"},
		{"\n" + `@timeout(5) ritual g() {}`, "2:1: this clash may falter with words: add salvage, or let the ritual falter too"},
		{`@timeout(5, "x") ritual g() falters number { falter 1 }`, "expected number, got words"},
		{`ward w falters number { falter 1 } @w ritual g() {}`, "ward 'w' falters with number, so ritual 'g' has to say that too"},
		{`distant ritual g()`, "'distant' is not allowed here"},
	}
	for _, tt := range tests {
		src := tt.src + "\nritual f() falters words { falter \"no\" }  ritual v(): number falters words { falter \"no\" }"
		_, err := Compile(src)
		if err == nil {
			t.Errorf("%s: compiled, want error %q", tt.src, tt.want)
		} else if !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: got error %q, want %q", tt.src, err, tt.want)
		}
	}
}

func FuzzEffects(f *testing.F) {
	f.Add("archetype P { x, w: words[] } reveal ritual f(s: words): P falters words { immortal p: P = reveal(json, s); p.w = imprint(json, p).split(\",\"); p.x = isNaN(Number(s)) ? 0 : 1; give reveal(json, s) salvage p }")
	f.Add(hosts + "reveal ritual f(n): words falters Trouble { bury console.log(`${n}`); chant (n > 0) { n--; coven 2 (immortal s of [\"a\"]) found(s, n) } give clash { found(\"x\", 1); { slumber(n); give \"y\" } } salvage (w) { ask (n) falter w; give \"z\" } }")
	f.Add(`@retry(3, 5) @timeout(9) reveal ritual f(): number falters words { slumber(1); give 1 } console.log(f() salvage 2)`)
	f.Fuzz(func(t *testing.T, src string) {
		Compile(src) // must return an error rather than panic
	})
}

// TestWaitingConformance runs the shared test program with every number and
// text coming from a ritual that may wait, and sometimes does.
func TestWaitingConformance(t *testing.T) {
	src := conformanceSource(t)
	lines := strings.Split(src, "\n")
	toks := tokenize(src, 0)
	number := regexp.MustCompile(`^(0[xXbBoO]\w+|[\d_]*\.?[\d_]*([eE][+-]?\d+)?)`)
	text := regexp.MustCompile(`^("(\\.|[^"\\])*"|'(\\.|[^'\\])*')`)
	count := 0
	for i := len(toks) - 1; i >= 0; i-- {
		line := &lines[max(toks[i].pos.Line-1, 0)]
		at := []rune(*line)
		start := toks[i].pos.Col - 1
		if start < 0 || start >= len(at) {
			continue
		}
		before, rest := string(at[:start]), string(at[start:])
		lit, name := "", "$n"
		if toks[i].kind == tNumber {
			lit = number.FindString(rest)
		} else if lit = text.FindString(rest); lit != "" {
			name = "$s"
		}
		if lit != "" {
			*line = before + name + "(" + lit + ")" + rest[len(lit):]
			count++
		}
	}
	if count < 300 {
		t.Fatalf("only %d literals changed", count)
	}
	waiting := strings.Join(lines, "\n") + `
		mortal $count = 0
		ritual $wait() { $count++; ask ($count < 100 || $count % 1999 === 0) slumber(0) }
		ritual $n(v): number { $wait(); give v }
		ritual $s(v: words): words { $wait(); give v }`
	if got, want := run(t, waiting, ""), run(t, src, ""); got != want {
		g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
		for i := range min(len(g), len(w)) {
			if g[i] != w[i] {
				t.Errorf("line %d:\n  plain:   %s\n  waiting: %s", i+1, w[i], g[i])
			}
		}
		t.Errorf("%d and %d lines", len(w), len(g))
	}
}

// TestValid checks that whatever compiles is valid WebAssembly, for the
// programs that fuzzing has found so far.
func TestValid(t *testing.T) {
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Skip(err)
	}
	files, _ := filepath.Glob(filepath.Join(cache, "go-build/fuzz/ritual/compiler/Fuzz*/*"))
	dir := t.TempDir()
	n := 0
	for _, file := range files {
		data, _ := os.ReadFile(file)
		_, lit, _ := strings.Cut(string(data), "\nstring(")
		src, err := strconv.Unquote(strings.TrimSuffix(strings.TrimSpace(lit), ")"))
		if err != nil {
			continue
		}
		if wasm, err := Compile(src); err == nil {
			n++
			os.WriteFile(filepath.Join(dir, filepath.Base(file)+".wasm"), wasm, 0o644)
		}
	}
	if n == 0 {
		t.Skip("nothing fuzzed yet")
	}
	if out := node(t, "testdata/validate.mjs", dir); out != "" {
		t.Error(out)
	}
	t.Logf("%d of %d programs compile", n, len(files))
}

// What a ritual gives does not matter when it falters, but it has to have the right type.
func TestFalterTypes(t *testing.T) {
	if got := run(t, `ritual a(n: int): int falters words { ask (n > 1) falter "a"; give n; }
		ritual b(x: float): float falters words { ask (x > 1) falter "b"; give x; }
		ritual c(x: float): float2 falters words { ask (x > 1) falter "c"; give float2(x); }
		tell(a(1) salvage 7, a(2) salvage 7, b(0.5) salvage 7, b(2) salvage 7, c(1) salvage float2(7), c(2) salvage float2(7));`, ""); got != "1 7 0.5 7 1,1 7,7" {
		t.Error(got)
	}
}
