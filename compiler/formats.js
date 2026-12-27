// TOML and CSV for the loader. The compiler adds this to the generated module
// only if the program uses them. host/toml.go and host/csv.go do exactly the
// same, with the same messages.
export const formats = (() => {
  const count = (s, end) => {
    let n = 0;
    for (let i = s.indexOf("\n"); i >= 0 && i < end; i = s.indexOf("\n", i + 1)) n++;
    return n;
  };

  // ---- TOML 1.0 and 1.1; dates and times become words ----

  const DATE = /\d{4}-(?:0[1-9]|1[0-2])-(?:0[1-9]|[12]\d|3[01])(?:[Tt ](?:[01]\d|2[0-3]):[0-5]\d(?::(?:[0-5]\d|60)(?:\.\d+)?)?(?:[Zz]|[+-](?:[01]\d|2[0-3]):[0-5]\d)?)?/y;
  const TIME = /(?:[01]\d|2[0-3]):[0-5]\d(?::(?:[0-5]\d|60)(?:\.\d+)?)?/y;
  const DECIMAL = /^[+-]?(?:0|[1-9](?:_?\d)*)(?:\.\d(?:_?\d)*)?(?:[eE][+-]?\d(?:_?\d)*)?$/;
  const RADIX = /^0(?:x[0-9a-fA-F](?:_?[0-9a-fA-F])*|o[0-7](?:_?[0-7])*|b[01](?:_?[01])*)$/;
  const ESCAPES = { b: "\b", t: "\t", n: "\n", f: "\f", r: "\r", e: "\x1b", '"': '"', "\\": "\\" };

  // How a table came to be decides what may still be added to it.
  const IMPLICIT = 1; // by a header of a table inside it
  const HEADER = 2; // by its own header
  const DOTTED = 3; // by a dotted name
  const INLINE = 4; // as a value

  function parseTOML(source) {
    const s = source.replace(/^\ufeff/, "").replaceAll("\r\n", "\n");
    let i = 0;
    const fail = (what, at = i) => {
      throw new Error(`line ${count(s, at) + 1}: ${what}`);
    };
    const match = (re) => {
      re.lastIndex = i;
      const m = re.exec(s);
      if (!m) return "";
      i = re.lastIndex;
      return m[0];
    };
    const space = () => match(/[ \t]+/y);
    const blank = () => {
      while (match(/[ \t\n]+|#[^\n]*/y));
    };
    const control = s.search(/[\x00-\x08\x0b-\x1f\x7f]/);
    if (control >= 0) fail("a control character is not allowed here", control);

    const kinds = new Map();
    const table = (kind) => {
      const t = Object.create(null);
      kinds.set(t, kind);
      return t;
    };
    const isTables = (v) => Array.isArray(v) && kinds.get(v.at(-1)) === HEADER;

    function text() {
      const start = i, q = s[i], many = s.startsWith(q.repeat(3), i);
      i += many ? 3 : 1;
      if (many && s[i] === "\n") i++;
      let out = "";
      for (;;) {
        out += match(q === '"' ? /[^"\\\n]+/y : /[^'\n]+/y);
        const at = i, c = s[i];
        if (c === undefined || (c === "\n" && !many)) fail("this text is never closed", start);
        if (c === "\n") {
          out += c;
          i++;
        } else if (c === q) {
          if (!many) {
            i++;
            return out;
          }
          const quotes = match(q === '"' ? /"{1,5}/y : /'{1,5}/y).length;
          if (quotes >= 3) return out + q.repeat(quotes - 3);
          out += q.repeat(quotes);
        } else {
          i++; // a backslash
          if (many && match(/[ \t]*\n[ \t\n]*/y)) continue;
          const e = s[i++] ?? "";
          const size = { x: 2, u: 4, U: 8 }[e];
          if (size) {
            const hex = s.slice(i, i + size), code = parseInt(hex, 16);
            if (hex.length < size || /[^0-9a-fA-F]/.test(hex) || code > 0x10ffff || (code >= 0xd800 && code < 0xe000)) {
              fail("this escape is not a character", at);
            }
            out += String.fromCodePoint(code);
            i += size;
          } else if (Object.hasOwn(ESCAPES, e)) {
            out += ESCAPES[e];
          } else {
            fail("this escape is unknown", at);
          }
        }
      }
    }

    // names reads a name such as a.b."c d".
    function names() {
      const out = [];
      do {
        space();
        const quoted = s[i] === '"' || s[i] === "'";
        if (quoted && s.startsWith(s[i].repeat(3), i)) fail("expected a name");
        const name = quoted ? text() : match(/[A-Za-z0-9_-]+/y);
        if (!quoted && !name) fail("expected a name");
        out.push(name);
        if (out.length > 1000) fail("this is nested too deeply");
        space();
      } while (s[i] === "." && ++i);
      return out;
    }

    // inside finds or makes the table that holds the last of the names.
    function inside(t, path, dotted, at) {
      for (const name of path.slice(0, -1)) {
        let next = t[name];
        if (next === undefined) next = t[name] = table(dotted ? DOTTED : IMPLICIT);
        else if (!dotted && isTables(next)) next = next.at(-1);
        else if (dotted ? kinds.get(next) !== DOTTED : !kinds.has(next) || kinds.get(next) === INLINE) {
          fail(`nothing can be added to '${name}' here`, at);
        }
        t = next;
      }
      return t;
    }

    function pair(t, depth) {
      const at = i, path = names();
      if (s[i] !== "=") fail("expected = after the name");
      i++;
      space();
      const v = value(depth + path.length);
      t = inside(t, path, true, at);
      const name = path.at(-1);
      if (t[name] !== undefined) fail(`'${name}' is there twice`, at);
      t[name] = v;
    }

    function value(depth) {
      if (depth > 1000) fail("this is nested too deeply");
      const at = i, c = s[i];
      if (c === '"' || c === "'") return text();
      if (c === "[" || c === "{") {
        const isArray = c === "[", end = isArray ? "]" : "}";
        const out = isArray ? [] : table(INLINE);
        i++;
        for (;;) {
          blank();
          if (s[i] === end) break;
          if (isArray) out.push(value(depth + 1));
          else pair(out, depth);
          blank();
          if (s[i] === end) break;
          if (s[i] !== ",") fail(`expected , or ${end}`);
          i++;
        }
        i++;
        return out;
      }
      const when = match(DATE) || match(TIME);
      if (when) return when;
      const word = match(/[A-Za-z0-9_+.-]+/y);
      if (word === "true" || word === "false") return word === "true";
      if (DECIMAL.test(word) || RADIX.test(word)) return Number(word.replaceAll("_", ""));
      if (/^[+-]?inf$/.test(word)) return word[0] === "-" ? -Infinity : Infinity;
      if (/^[+-]?nan$/.test(word)) return NaN;
      return fail("this is not a value", at);
    }

    const root = table(HEADER);
    let now = root;
    for (;;) {
      blank();
      if (i >= s.length) return root;
      if (s[i] === "[") {
        const at = i, many = s[i + 1] === "[", end = many ? "]]" : "]";
        i += end.length;
        const path = names(), name = path.at(-1);
        if (!s.startsWith(end, i)) fail(`expected ${end} after the name`);
        i += end.length;
        const t = inside(root, path, false, at), old = t[name];
        if (old === undefined) {
          now = table(HEADER);
          t[name] = many ? [now] : now;
        } else if (many && isTables(old)) {
          old.push(now = table(HEADER));
        } else if (!many && kinds.get(old) === IMPLICIT) {
          kinds.set(now = old, HEADER);
        } else {
          fail(`'${name}' is there twice`, at);
        }
      } else {
        pair(now, 0);
      }
      space();
      match(/#[^\n]*/y);
      if (i < s.length && s[i] !== "\n") fail("expected the end of the line");
    }
  }

  function toTOML(root, rootType, types) {
    const out = [];
    const around = new Set();
    const isArchetype = (type) => Object.hasOwn(types.archetypes, type);
    const quote = (s) => JSON.stringify(s.toWellFormed()).replaceAll("\x7f", "\\u007f");
    const key = (name) => (/^[A-Za-z0-9_-]+$/.test(name) ? name : quote(name));
    const within = (archetype, fn) => {
      if (around.has(archetype)) throw new TypeError("this archetype contains itself, so it cannot become TOML");
      around.add(archetype);
      const result = fn();
      around.delete(archetype);
      return result;
    };

    function inline(v, type) {
      if (typeof v === "number") {
        if (Number.isNaN(v)) return "nan";
        if (Math.abs(v) === Infinity) return v < 0 ? "-inf" : "inf";
        const s = String(v); // an integer has to fit in 64 bits, other numbers need not
        return Math.abs(v) >= 2 ** 63 && !s.includes("e") ? s + ".0" : s;
      }
      if (type === "boolean") return String(v);
      if (Array.isArray(v)) return `[${v.map((x) => inline(x, type.slice(0, -2))).join(", ")}]`;
      if (!isArchetype(type)) return quote(v);
      const fields = within(v, () => types.archetypes[type].map(([name, t]) => `${key(name)} = ${inline(v[name], t)}`));
      return fields.length ? `{ ${fields.join(", ")} }` : "{}";
    }

    function section(archetype, type, path) {
      const later = [];
      for (const [name, t] of types.archetypes[type]) {
        const v = archetype[name];
        if (isArchetype(t)) later.push([name, t, [v], "[", "]"]);
        else if (t.endsWith("[]") && isArchetype(t.slice(0, -2)) && v.length) later.push([name, t.slice(0, -2), v, "[[", "]]"]);
        else out.push(`${key(name)} = ${inline(v, t)}\n`);
      }
      for (const [name, t, archetypes, open, close] of later) {
        for (const r of archetypes) {
          within(r, () => {
            out.push(`${out.length ? "\n" : ""}${open}${path}${key(name)}${close}\n`);
            section(r, t, `${path}${key(name)}.`);
          });
        }
      }
    }
    within(root, () => section(root, rootType, ""));
    return out.join("");
  }

  // ---- CSV: archetypes with a header, or arrays of cells without one ----

  const rowOf = (type) => (type.endsWith(",]") ? type.slice(0, -2) + "]" : type.slice(0, -2));

  function parseCSV(s, type, types, by) {
    const fail = (line, what) => {
      throw new Error(`line ${line}: ${what}`);
    };
    const rows = [];
    let i = s[0] === "\ufeff" ? 1 : 0, line = 1;
    const newline = () => {
      const size = s[i] === "\n" ? 1 : s[i] === "\r" && s[i + 1] === "\n" ? 2 : 0;
      i += size;
      if (size) line++;
      return size > 0;
    };
    while (i < s.length) {
      if (newline()) continue; // an empty line
      const row = { line, cells: [] };
      rows.push(row);
      for (;;) {
        let end = i;
        if (s[i] === '"') {
          for (end++; ; end += 2) {
            end = s.indexOf('"', end);
            if (end < 0) fail(line, "this quote is never closed");
            if (s[end + 1] !== '"') break;
          }
          const cell = s.slice(i + 1, end);
          row.cells.push(cell.replaceAll('""', '"'));
          line += count(cell, cell.length);
          i = end + 1;
        } else {
          while (end < s.length && s[end] !== by && s[end] !== "\n" && s[end] !== '"') end++;
          if (s[end] === '"') fail(line, "a cell with quotes in it must be in quotes itself");
          if (s[end] === "\n" && end > i && s[end - 1] === "\r") end--;
          row.cells.push(s.slice(i, end));
          i = end;
        }
        if (i >= s.length || newline()) break;
        if (s[i] !== by) fail(line, "expected the end of the cell after the quote");
        i++;
      }
    }

    const cell = (text, t, line, name) => {
      const bad = (what) => fail(`${line}, ${name}`, what);
      if (t === "string") return text;
      if (["number", "float", "half", "int", "byte", "tiny"].includes(t)) {
        const x = Number(text);
        if (text.trim() === "" || (Number.isNaN(x) && text !== "NaN")) bad("expected number");
        const [low, high] = { int: [-2147483648, 2147483647], byte: [0, 255], tiny: [-128, 127] }[t] ?? [];
        if (high && !(Number.isInteger(x) && x >= low && x <= high)) bad(`expected ${t === "int" ? "an" : "a"} ${t} (${low} to ${high})`);
        return x;
      }
      if (t === "boolean") {
        if (["true", "TRUE", "True"].includes(text)) return true;
        if (["false", "FALSE", "False"].includes(text)) return false;
        bad("expected true or false");
      }
      if (!types.glyphs[t].includes(text)) bad(`expected one of the ${t} values (${types.glyphs[t].join(", ")})`);
      return text;
    };
    const row = rowOf(type);
    if (row.endsWith("[]")) {
      return rows.map(({ line, cells }) => cells.map((c, i) => cell(c, row.slice(0, -2), line, `cell ${i + 1}`)));
    }
    const header = rows.shift()?.cells ?? [];
    const columns = types.archetypes[row].map(([name, t]) => {
      const at = header.indexOf(name);
      if (at < 0) throw new Error(`the column '${name}' is missing`);
      if (header.includes(name, at + 1)) throw new Error(`the column '${name}' is there twice`);
      return [name, t, at];
    });
    return rows.map(({ line, cells }) => {
      if (cells.length !== header.length) fail(line, `expected ${header.length} cells, got ${cells.length}`);
      const archetype = {};
      for (const [name, t, at] of columns) archetype[name] = cell(cells[at], t, line, name);
      return archetype;
    });
  }

  function toCSV(rows, type, types, by) {
    const row = rowOf(type);
    const write = (cells) => cells.map((c) => {
      const s = String(c);
      const plain = s === "" ? cells.length > 1 : !/["\n\r\ufeff]|^[ \t]|[ \t]$/.test(s) && !s.includes(by);
      return plain ? s : `"${s.replaceAll('"', '""')}"`;
    }).join(by) + "\n";
    if (row.endsWith("[]")) return rows.map(write).join("");
    const names = types.archetypes[row].map(([name]) => name);
    return write(names) + rows.map((r) => write(names.map((name) => r[name]))).join("");
  }

  return { toml: { parse: parseTOML, write: toTOML }, csv: { parse: parseCSV, write: toCSV, typed: true } };
})();
