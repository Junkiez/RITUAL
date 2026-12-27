// Which parts of a program have which color, close to editors/zed/languages/ritual/highlights.scm
// but without a parser: a word is judged by those next to it. The colors are in play.css.
// editors/intellij/src/ritual/Colors.java is the same in Java; change both.

const kinds = new Map(Object.entries({
  control: "ask bury chant clash continue coven divine do else is evoke as from of salvage",
  return: "banish falter give",
  declaration: "archetype glyph ritual runes sigil spirit",
  modifier: "distant falters reveal summon",
  immortal: "immortal",
  mortal: "mortal",
  enchantment: "enchantment unleash ward",
  curse: "curse doom",
  boolean: "yes no",
  builtin: "void NaN Infinity",
  "type builtin": "number thuth words int float half byte tiny vector matrix cube float2 float3 float4 float4x4 tome artifact vision packed",
  special: "Math console",
}).flatMap(([kind, words]) => words.split(" ").map((w) => [w, kind])));

const formats = new Set(["json", "toml", "csv", "safetensors"]);
// What the next bracket holds after one of these.
const opens = { archetype: "fields", evoke: "values", glyph: "glyph", ritual: "params", runes: "params", sigil: "params", enchantment: "params", ward: "params" };

const token = new RegExp([
  "(?<comment>\\/\\/.*|\\/\\*[^]*?(?:\\*\\/|$))",
  "(?<text>\"(?:\\\\[^]|[^\"\\\\\\n])*\"?|'(?:\\\\[^]|[^'\\\\\\n])*'?)",
  "(?<number>\\b\\d[\\w.]*)",
  "(?<name>[\\p{L}_$][\\p{L}\\p{N}_$]*)",
  "(?<mark>[`{}()[\\]])",
  "(?<stop>[;,.])",
  "(?<sign>[-+*/%&|^=<>!?~#@:]+)",
].join("|"), "gu");
const lambda = /\([\p{L}\p{N}_$\s,:<>[\]?]*\)\s*=>/uy;

// Calls add(from, to, kind) for the parts of the text that have a color. Inside ${ } in a
// template it starts at "from", and gives the place of the last bracket.
export function color(text, from = 0, hole = false, add) {
  const inside = []; // what each open bracket holds
  let next = ""; // what the next one will
  let before = "", earlier = ""; // the last two parts, without comments
  for (;;) {
    token.lastIndex = from;
    const m = token.exec(text);
    if (!m) return text.length;
    from = token.lastIndex;
    const at = m.index, { comment, text: quoted, number, name, mark, stop } = m.groups;
    if (comment) {
      add(at, from, "comment");
      continue;
    }
    if (quoted) words(text, at, from, add);
    else if (number) add(at, from, "number");
    else if (name) {
      const after = /^\s*(=>|[^\s]?)/.exec(text.slice(from, from + 40))[1];
      const kind = judge(name, before, earlier, after, inside.at(-1));
      if (kind) add(at, from, kind);
      if (before !== "." && opens[name]) next = opens[name];
    } else if (mark === "`") from = template(text, at, add);
    else if (mark) {
      if ("({[".includes(mark)) {
        lambda.lastIndex = at;
        inside.push(mark === "(" && lambda.test(text) ? "params" : next);
        next = "";
      } else if (mark === "}" && hole && !inside.length) return at;
      else inside.pop();
      add(at, from, "punctuation");
    } else {
      if (m[0] === ";") next = "";
      // An "@" in front of a declaration is a charm.
      const charm = m[0] === "@" && /^\s*(@\w+(\([^)]*\))?\s*)*$/.test(text.slice(text.lastIndexOf("\n", at) + 1, at));
      // The second half of a ? b : c has a space in front, and the "?" of a type has none.
      const spaced = /\s/.test(text[at - 1] ?? " ");
      const ofType = m[0] === "?" && !spaced && (/[\]>]/.test(before) || kinds.get(before)?.startsWith("type") || /^[A-Z]/.test(before));
      add(at, from, charm ? "attribute" : ofType ? "type builtin" : stop || m[0] === ":" && !spaced ? "punctuation" : "operator");
      earlier = before;
      before = charm ? "charm" : m[0];
      continue;
    }
    earlier = before;
    before = m[0];
  }
}

function judge(name, before, earlier, after, inside) {
  if (before === "charm") return "attribute";
  if (before === ".") {
    if (after === "(" || earlier === "Math" && !/^[A-Z]/.test(name)) return "function";
    return /^[A-Z][A-Z0-9_]*$/.test(name) || /^[A-Z].*[a-z]/.test(earlier) ? "constant" : "property";
  }
  const first = "({[,".includes(before || " ");
  if (first && inside === "params" && ":,)".includes(after || " ")) return "parameter";
  if (first && (inside === "fields" && ":,}".includes(after || " ") || inside === "values" && after === ":")) return "property";
  if (first && inside === "glyph") return "constant";
  if (before === "(" && (earlier === "imprint" || earlier === "reveal") && formats.has(name)) return "builtin";
  const kind = kinds.get(name);
  if (before === "ritual" || after === "(" && (name === "reveal" || name === "String" || name === "Number" || kind === "type builtin")) return "function";
  // These may be names as well.
  const variable = name === "from" ? !/["'}]/.test(before[0]) && !/["']/.test(after) : /^(half|int|float|byte|tiny)$/.test(name) && !/^(:|<|,|\|)$/.test(before) && !/^[[]/.test(after);
  if (kind && !variable) return kind;
  if (after === "=>" && /^[^\p{L}_$]|^$/u.test(before) && !/^[A-Z]/.test(name)) return "parameter";
  if (/^[A-Z]([^]*[a-z]|$)/.test(name)) return "type";
  if (/^[A-Z][A-Z0-9_]+$/.test(name)) return "constant";
  return after === "(" || before === "|>" ? "function" : "";
}

// Words in quotes, where \n and the like have a color of their own.
function words(text, from, to, add) {
  const escape = /\\(?:u\{?[\da-fA-F]*\}?|x[\da-fA-F]{0,2}|[^])/g;
  escape.lastIndex = from;
  for (let m; (m = escape.exec(text)) && m.index < to; ) {
    add(from, m.index, "text");
    add(m.index, from = Math.min(escape.lastIndex, to), "escape");
  }
  add(from, to, "text");
}

// A template that starts at "from"; gives where it ends.
function template(text, from, add) {
  const stop = /\\[^]|`|\$\{/g;
  stop.lastIndex = from + 1;
  for (let m; (m = stop.exec(text)); ) {
    if (m[0] === "`") return words(text, from, stop.lastIndex, add), stop.lastIndex;
    if (m[0] !== "${") continue;
    words(text, from, m.index, add);
    add(m.index, m.index + 2, "hole");
    const end = color(text, m.index + 2, true, add);
    if (end === text.length) return end;
    add(end, end + 1, "hole");
    stop.lastIndex = from = end + 1;
  }
  words(text, from, text.length, add);
  return text.length;
}
