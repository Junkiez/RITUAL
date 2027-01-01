package compiler

import "testing"

const spiritSrc = `
archetype Num { at, value }
archetype Add { at, left: Expr, right: Expr }
archetype Neg { at, x: Expr, note: words? }
archetype Lone { n }
spirit Expr { Num, Add, Neg }
glyph Color { red, green, blue }
ritual num(v): Num { give evoke Num { at: 1, value: v }; }
ritual add(l: Expr, r: Expr): Add { give evoke Add { at: 2, left: l, right: r }; }
ritual calc(e: Expr): number {
  divine (e) {
    Num n => give n.value;
    Add a => give calc(a.left) + calc(a.right);
    Neg n => { give -calc(n.x); }
  }
}
archetype Node { v, next: Node? }
ritual find(list: words[], w: words): words? { chant (immortal x of list) ask (x === w) give x; give void; }
`

func TestSpirits(t *testing.T) {
	expect(t, spiritSrc, []struct{ src, want string }{
		{`tell(calc(add(num(1), evoke Neg { at: 3, x: num(5), note: void })));`, "-4"},
		{`immortal e: Expr = add(num(1), num(2)); tell(e.at, e is Add, e is Num, e); e.at = 9; tell(e.at);`, "2 true false Add { at: 2, left: Num { at: 1, value: 1 }, right: Num { at: 1, value: 2 } }\n9"},
		{`ritual f(e: Expr): number { ask (e is Add && e.left is Num) give e.at; ask (!(e is Num)) give 0; give e.value; } tell(f(add(num(1), num(2))), f(num(7)));`, "2 7"},
		{`immortal l: Expr[] = [num(1), add(num(2), num(3))]; l.push(num(4)); l[0] = num(8); tell(l.map(e => calc(e)), l.filter(e => e is Num).length);`, "8,5,4 2"},
		{`immortal e: Expr = 1 < 2 ? num(3) : add(num(1), num(1)); tell(calc(e));`, "3"},
		{`ritual f(c: Color): words { divine (c) { Color.red => give "R"; Color.green, Color.blue => give "GB"; } } tell(f(Color.red), f(Color.blue));`, "R GB"},
		{`ritual f(s: words): number { divine (s) { "+", "-" => give 1; "*" => give 2; else => give 0; } } tell(f("-"), f("*"), f("?"));`, "1 2 0"},
		{`immortal e: Expr = num(3); divine (e) { Num, Add x => tell(x.at); Neg => {} }`, "1"},
		{`immortal d: tome<words, Expr> = { "a": num(4) }; d["b"] = add(num(1), num(1)); tell(calc(d["b"]), calc(d.get("c", num(9))));`, "2 9"},
		{`spirit Leaf { Num, Lone } spirit Any { Num, Add, Neg, Lone } ritual all(l: Any[]): number { mortal n = 0; chant (immortal a of l) divine (a) { Num x => n += x.value; Lone x => n += x.n; else => n += 100; } give n; } immortal l: Leaf = evoke Lone { n: 5 }; immortal e: Expr = add(num(1), num(1)); tell(all([l, e, num(2)]));`, "107"},
		{`spirit Leaf { Num, Lone } immortal l: Leaf = num(1); immortal e: Expr = l;`, "expected Expr, got Leaf"},
		{`immortal a = num(1); immortal e: Expr = a; tell(e === a, e !== num(1));`, "true true"},
		{`mortal keep: Expr = num(0); chant (immortal i := range(200000)) keep = add(num(i), i % 100 === 0 ? num(0) : keep);
			ritual depth(e: Expr): number { ask (e is Add) give 1 + depth(e.right); give 0; }
			ritual later() { slumber(1); tell(depth(keep), calc(keep) > 0); } later();`, "100 true"},
		{`mortal seen = 0; immortal n = num(1); immortal e: Expr = n; curse (n.at > 5) seen++; e.at = 6; tell(seen);`, "1"},
		{`ritual w(e: Expr): number { slumber(1); give e.at; } ritual g(e: Expr): number { divine (e) { Num n => give w(n) + n.value; else => give w(e); } } tell(g(num(5)), g(add(num(1), num(1))));`, "6 2"},

		{`ritual f(e: Expr): thuth { give e is Num || e is Neg && f(e.x); } ritual g(n: words?): thuth { give n === void || n.length > 1; } tell(f(num(1)), f(add(num(1), num(1))), f(evoke Neg { at: 1, x: num(1), note: void }), g(void), g("a"));`, "true false true true false"},

		{`immortal e: Expr = num(1); divine (e) { Num n => {} Add => {} }`, "this divine forgets Neg; add it, or: else => { }"},
		{`immortal e: Expr = num(1); tell(e.value);`, "Add has no field 'value', so this only works after asking what it is"},
		{`immortal e: Expr = num(1); divine (e) { Num => {} Num => {} else => {} }`, "'Num' is there twice"},
		{`immortal e: Expr = num(1); tell(e is Lone);`, "Expr is one of Num, Add, Neg, but never Lone"},
		{`immortal e: Expr = evoke Lone { n: 1 };`, "expected Expr, got Lone"},
		{`immortal e: Expr = num(1); immortal n: Num = e;`, "expected Num, got Expr"},
		{`tell(num(1) is Num);`, "this is always Num"},
		{`immortal e: Expr = num(1); ask (e) tell(1);`, "Expr is neither yes nor no; ask what it is: x is Num"},
		{`mortal e: Expr = num(1); ask (e is Num) tell(e.value);`, "Add has no field 'value'"},
		{`spirit Bad { Color }`, "'Color' is not an archetype"},
		{`archetype Egg { h: Hen } archetype Hen { e: Egg }`, "can never be made"},
		{`reveal ritual f(e: Expr) { }`, "Expr cannot go to JavaScript or come from there yet"},
		{`immortal s = imprint(json, add(num(1), num(2)));`, "Add cannot become JSON yet"},
	})
}

func TestVoid(t *testing.T) {
	expect(t, spiritSrc, []struct{ src, want string }{
		{`ritual f(n: words?): words { ask (n === void) give "nobody"; give n + "!"; } tell(f(void), f("Mira"), f("") + "|");`, "nobody Mira! !|"},
		{`mortal s: words; ritual f(n: words?): words { give n ?? "none"; } tell(f(s) + "|");`, "|"},
		{`mortal list: Node? = void; chant (immortal i := range(4)) list = evoke Node { v: i, next: list };
			ritual sum(n: Node?): number { ask (immortal x := n) give x.v + sum(x.next); give 0; } tell(sum(list));`, "6"},
		{`ask (immortal x := find(["a", "b"], "b")) tell(x); else tell("nay"); ask (immortal x := find(["a"], "b")) tell(x); else tell("nay");`, "b\nnay"},
		{`tell(find(["a"], "b") ?? "none", find(["a"], "a") ?? "none"); immortal m: words?[] = ["a", void]; tell(m, m[1] === void);`, "none a\na,void true"},
		{`ritual f(e: Expr?): number { divine (e) { Num n => give n.value; void => give -1; else => give 0; } } tell(f(void), f(num(3)), f(add(num(1), num(1))));`, "-1 3 0"},
		{`ritual f(a: words?, b: words?): number { ask (a === void || b === void) give 0; give a.length + b.length; } tell(f("ab", "c"), f("a", void));`, "3 0"},
		{`ritual f(a: number[]?): number { give a !== void && a.length > 1 ? a[1] : 0; } tell(f([1, 2]), f(void));`, "2 0"},
		{`mortal n = 3; immortal s = n > 2 ? "big" : void; tell(s ?? "small");`, "big"},
		{`immortal p: number[]?[] = [[1], void, [2, 3]]; mortal n = 0; chant (immortal x of p) { ask (x === void) continue; n += x.length; } tell(n);`, "3"},
		{`ritual first<T>(l: T[]): T? { ask (l.length > 0) give l[0]; give void; } immortal none: words[] = []; tell(first(["x"]) ?? "-", first(none) ?? "-");`, "x -"},
		{`mortal last: words? = void; immortal m = float[2, 2]; chant (immortal i := range(3000)) { immortal v = float[200] + i; ask (i % 1000 === 0) last = "at " + sum(v); } tell(last ?? "");`, "at 400000"},
		{`ritual w(): words? { slumber(1); give void; } ritual v(): words? { slumber(1); give "v"; } ritual g(): words { give (w() ?? "none") + (v() ?? "none"); } tell(g());`, "nonev"},
		{`ritual a(): words falters words { falter "x"; } immortal r: words? = a() salvage void; tell(r === void);`, "true"},

		{`ritual f(n: words?) { tell(n.length); }`, "this may be void: it is words?; first ask (x !== void)"},
		{`ritual f(n: words?): words { give n; }`, "this may be void"},
		// the else of a divine is not the else of an ask in the arm before it
		{`ritual f(n: number): words { divine (n) { 1 => ask (n > 5) give "a"; 2 => ask (n > 1) { give "b"; } else => give "c"; } give "d"; } tell(f(1), f(2), f(3));`, "d b c"},
		{`mortal n: words? = "a"; ask (n !== void) tell(n.length);`, "this may be void"},
		{`ritual f(n: words?) { ask (n !== void) tell(n.length); n = void; }`, "this may be void"},
		{`ritual f(l: number[], n: words?) { ask (n !== void) tell(l.map(x => (n = void) === void ? 1 : n.length)); }`, "this may be void"},
		{`immortal n = void;`, "say what 'n' is if it is not void"},
		{`immortal n = "a"; ask (n === void) tell(1);`, "this is always there: it is words, not words?"},
		{`immortal n = "a" ?? "b";`, "'??' is not needed"},
		{`mortal n: number? = void;`, "number? does not work"},
		{`mortal c: Color? = void;`, "Color? does not work"},
		{`immortal n: words = void;`, "words cannot be void; if it should, make it words?"},
		{`ritual f(n: words?) { ask (n) tell(1); }`, "this may be void"},
	})
}

func TestWords(t *testing.T) {
	expect(t, "", []struct{ src, want string }{
		{`immortal none: words[] = []; tell(["a", "bc", ""].join("--"), ["x", "y"].join(), none.join("z") + "|");`, "a--bc-- x,y |"},
		{`tell(String.fromCharCode(82, 0xD83D, 0xDE08), String.fromCharCode([72, 105]), String.fromCharCode() + "|");`, "R😈 Hi |"},
		{`tell(toHex(toUtf8("añ€😈")), fromUtf8(toUtf8("añ€😈")), toHex(toUtf8(String.fromCharCode(0xD83D))));`, "61c3b1e282acf09f9888 añ€😈 efbfbd"},
		{`tell(fromUtf8(bytes([0x41, 0xFF, 0xC0, 0x80, 0xED, 0xA0, 0x80, 0xE2])).split("").map(c => c.charCodeAt(0)));`, "65,65533,65533,65533,65533,65533,65533,65533"},
		{`tell("hello".indexOf("l"), "hello".includes("ell"), "hello".startsWith("he"), "hello".endsWith("lo"), "a".indexOf("abc"), "x".indexOf(""), "ab".endsWith("cab"));`, "2 true true true -1 0 false"},
		{`tell(["a", "b"].indexOf("b"), [1, 2].includes(3), [1.5, 2].indexOf(2));`, "1 false 1"},
		{`mortal l: words[] = []; chant (immortal i := range(200000)) l.push("a"); tell(l.join("").length);`, "200000"},
		{`tell([1, 2].join(","));`, "join() works with words[]; make them first"},
	})
}
