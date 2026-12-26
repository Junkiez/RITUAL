package compiler

import (
	"bytes"
	"encoding/binary"
	"math"
	"strings"
	"testing"
)

func TestArchetypeCharms(t *testing.T) {
	const heroes = `mortal made = 0;
enchantment counted { immortal it = unleash(); made++; tell("made", made); give it; }
enchantment born(at) { immortal h = unleash(); h.id = at + made; give h; }
ward alive(hp: float) { ask (hp < 0) doom ` + "`hp cannot be ${hp}`" + `; }
ward within(hp: float, max: float) { tell("within", hp, max); ask (hp > max) doom ` + "`${hp} is more than ${max}`" + `; }
ward any { tell("any"); }
ward placed(at: float3) { tell("at", at); }
@counted @born(100) @alive @within @placed
reveal archetype Hero { id, hp: float, max: float, at: float3, name: words, w: vector }
@any archetype Mob { id, hp: float }
spirit One { Hero, Mob }
ritual say(s: words, n): number { tell(s); give n; }
immortal h = evoke Hero { name: "Ada", id: say("id", 1), hp: say("hp", 5), max: 10, at: [1, 2, 3], w: [1, 2] };
`
	const start = "id\nhp\nwithin 5 10\nat 1,2,3\nmade 1\n"
	const net = `enchantment twice { immortal n = unleash(); n.w = n.w * 2; give n; }
ward small(k: float) { ask (k > 100) doom "k"; }
@twice @small archetype Net { w: vector, k: float }
ritual loss(n: Net): number { immortal m = evoke Net { k: n.k, w: n.w * 1 }; m.k = m.k * 3; m.k += 1; give sum(m.w) * m.k; }
immortal n = evoke Net { w: [1, 2], k: 2 };
`
	const box = `enchantment slow { slumber(1); immortal it = unleash(); slumber(1); give it; }
ward asks(n) falters words { slumber(1); ask (n > 5) falter ` + "`${n} is too much`" + `; }
@slow @asks archetype Box { n, tags: words[] }
ritual set(b: Box, n) falters words { b.n = n; b.n += 1; }
ritual box(n): Box falters words { give evoke Box { tags: ["a"], n }; }
immortal b = box(1) salvage (why) { doom why; };
`
	self := loadSelf(t, "../self/compiler.rit")
	for _, tt := range []struct{ src, want string }{
		{heroes + `tell(h);`, start + "id = 100\nhp = 5\nmax = 10\nat = [1, 2, 3]\nname = \"Ada\"\nw = [1, 2]"},
		{heroes + `h.hp = 7; h.id = 3; tell(h.hp += 1, h.hp++, ++h.hp, h.hp); h.max = 20;`, start + "within 7 10\nwithin 8 10\nwithin 9 10\nwithin 10 10\n8 8 10 10\nwithin 10 20"},
		{heroes + `h.at.y = 5; h.at += 1; h.at.x++; tell(h.at, h.w *= 2);`, start + "at 1,5,3\nat 2,6,4\nat 3,6,4\n3,6,4 2,4"},
		{heroes + `h.hp = -1; tell("not reached");`, start + "Doom: hp cannot be -1"},
		{heroes + `h.hp = 11; tell("not reached");`, start + "within 11 10\nDoom: 11 is more than 10"},
		{heroes + `immortal all: One[] = [h, evoke Mob { id: 1, hp: 2 }]; chant (immortal o of all) { o.id += 5; o.hp -= 1; tell(o.id, o.hp); }`,
			start + "any\nwithin 4 10\n105 4\nany\nany\n6 1"},
		{heroes + `immortal list = [h]; mortal i = 0; ritual next(): number { i++; give 0; } list[next()].hp++; tell(i, mirror(h).hp);`, start + "within 6 10\n1 6"},
		{`ward two(kids: Node[]) { ask (kids.length > 1) doom "two"; } ward next(to: Node?) { tell(to === void); } @two @next archetype Node { kids: Node[], to: Node? }
			immortal a = evoke Node { kids: [], to: void }; a.to = a; a.to = void; a.kids.push(a); a.kids.push(a); a.kids = a.kids;`, "true\nfalse\ntrue\nDoom: two"},
		{heroes + `evoke Hero { id: 1, hp: 11, max: 10, at: [0, 0, 0], name: "", w: [] }; tell("not reached");`, start + "within 11 10\nDoom: 11 is more than 10"},
		{box + `box(7) salvage (why) { tell(why); }; evoke Box { n: 8, tags: [] } salvage (why) { tell(why); }; tell(box(5).n salvage 0);`, "7 is too much\n8 is too much\n5"},
		{net + `tell(n.w, loss(n)); immortal g = gradient(loss(n)); tell(g.w, g.k);`, "2,4 84\n14,14 36"},
		{net + `ritual hot(): thuth { give n.k > 50; } curse (hot()) { tell("hot", n.k); } n.k = 60; n.k = 70; n.k = 101;`, "hot 60\nDoom: k"},
		{box + `tell(b); set(b, 2) salvage (why) { tell(why); }; tell(b.n); set(b, 5) salvage (why) { tell(why); }; tell(b.n); set(b, 9) salvage (why) { tell(why); }; tell(b.n);`,
			"n = 1\ntags = [\"a\"]\n3\n6 is too much\n5\n9 is too much\n5"},
		{`archetype P { x } enchantment keep { tell(1); give unleash(); } @keep archetype Q { p: P, on: thuth } ritual f(q: Q): Q { q.p.x++; q.on = !q.on; give q; } tell(f(evoke Q { p: evoke P { x: 1 }, on: no }));`,
			"1\non = true\n\n[p]\nx = 2"},
	} {
		if got := run(t, tt.src, ""); got != tt.want {
			t.Errorf("%s\ngot:\n%s\nwant:\n%s", strings.TrimPrefix(tt.src, heroes), got, tt.want)
		}
		for _, killable := range []bool{true, false} {
			if err := compareCompilers(self, []selfFile{{"", tt.src}}, killable); err != nil {
				t.Errorf("%s: %v", strings.TrimPrefix(tt.src, heroes), err)
			}
		}
	}
}

func TestArchetypeCharmMistakes(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{`ward c(n) {} @c archetype P { m }`, "1:14: ward 'c' needs a field named 'n', which archetype 'P' does not have"},
		{`ward c(n) {} @c archetype P { n: words }`, "ward 'c' needs 'n' to be number, but in archetype 'P' it is words"},
		{`ward c(n) {} @c(1) archetype P { n }`, "ward 'c' takes no values; it sees the fields of the archetype"},
		{`@nope archetype P { n }`, "1:1: no enchantment or ward is named 'nope'"},
		{`@relic archetype P { n }`, "@relic is only for rituals so far"},
		{`@retry(2) archetype P { n }`, "nothing here can falter"},
		{`enchantment e { give 1 } @e archetype P { n }`, "1:22: archetype 'P' should give P, got number (in enchantment 'e' on archetype 'P')"},
		{`enchantment e { unleash() } @e archetype P { n }`, "archetype 'P' must give P on every path (in enchantment 'e' on archetype 'P')"},
		{`enchantment e { falter "x" } @e archetype P { n }`, "'evoke' only falters if a ward of the archetype does; use doom here"},
		{`ward a falters words { falter "x" } ward b falters number { falter 1 } @a @b archetype P { n }`, "ward 'b' falters with number, but another ward of archetype 'P' with words"},
		{`ward c(n) falters words { falter "x" } @c archetype P { n } evoke P { n: 1 };`, "'evoke P' may falter with words: add salvage"},
		{`enchantment e {} @e runes P { n }`, "only a ritual or an archetype can be enchanted or warded"},
		{`ward c(n) falters words { falter "x" } @c archetype P { n } ritual f(p: P) { p.n = 2; }`, "ward 'c' may falter with words: add salvage"},
		{`ward c(n) {} @c archetype P { n } immortal p = evoke P { n: 1 }; p.n = "a";`, "cannot assign words to number"},
		{`ward c(n) {} @c archetype P { n } immortal p = evoke P { n: 1 }; p.m = 1;`, "archetype 'P' has no field 'm'"},
		{`ward c(v: float3) {} @c archetype P { v: float3 } immortal p = evoke P { v: [1, 2, 3] }; p.v.xy = 1;`, "'xy' cannot be changed, only one of them at a time"},
		{`ward c {} @c archetype P { n } ritual f(p: P?) { p.n = 1; }`, "this may be void"},
		{`ward c(n) {} @c archetype P { n } mortal x = 0; immortal p = evoke P { n: 1 }; curse (f()) {} ritual f(): thuth { p.n = 2; give yes; }`, "must not change anything"},
	} {
		if _, err := Compile(tt.src); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s\ngot %v\nwant %s", tt.src, err, tt.want)
		}
	}
}

// Changing a field that no ward names is compiled as if there were none at all.
func TestCharmsCostNothing(t *testing.T) {
	const ward = `ward c(x) { ask (x < 0) doom "no"; }`
	const rest = ` archetype A { x, y: float, p: float3 } reveal ritual f(a: A): A { a.y = 12345.5; a.y += a.x; a.y++; a.p.x = 3; give a; }`
	mark := binary.LittleEndian.AppendUint64(nil, math.Float64bits(12345.5))
	body := func(wasm []byte) []byte { // of f
		for _, p := range parts(wasm) {
			if strings.HasPrefix(p.name, "function") && bytes.Contains(p.body, mark) {
				return p.body
			}
		}
		return nil
	}
	plain, err := Compile(ward + "   " + rest)
	if err != nil {
		t.Fatal(err)
	}
	with, err := Compile(ward + " @c" + rest)
	if err != nil {
		t.Fatal(err)
	}
	if a, b := body(plain), body(with); a == nil || !bytes.Equal(a, b) {
		t.Errorf("got % x\nwant % x", b, a)
	}
}
