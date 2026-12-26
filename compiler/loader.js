// Loader for modules produced by the ritual compiler. Works in browsers and
// Node. The compiler copies it into every JS module it generates.
//
// Strings, arrays and archetypes are copied on the way in and out, based on the signatures
// the compiler stores in the "ritual" custom section.

// "cores" is how many may work on a big matrix multiplication: by default as
// many as there are, but in a browser only one unless the page is cross-origin
// isolated.
//
// "gpu" says whether big multiplications and chants with @gpu may run on the graphics card: "off", "auto"
// to use what turns out to be faster, or "on", which fails if there is none. It
// needs "webgpu" from webgpu.js, and an isolated page as well.
export async function load(source, { host = {}, formats, log = console.log, minHeap = 1 << 20, cores, gpu = "off", webgpu, behold } = {}) {
  let bytes = source;
  if (source instanceof URL && source.protocol === "file:") {
    bytes = await (await import("node:fs/promises")).readFile(source);
  } else if (source instanceof URL) {
    const res = await fetch(source);
    if (!res.ok) throw new Error(`cannot load ${source}: HTTP ${res.status}`);
    bytes = await res.arrayBuffer();
  }
  const module = await WebAssembly.compile(bytes);
  const [section] = WebAssembly.Module.customSections(module, "ritual");
  if (!section) throw new Error("not a ritual module");
  const types = JSON.parse(new TextDecoder().decode(section));

  let wasm; // instance exports
  // Views are created on demand: growing the memory detaches old buffers.
  const view = () => new DataView(wasm.memory.buffer);
  // A small vector, such as "float3", is a list of floats outside. In the program it has
  // no header, and is right inside what has it; its value here is where it is.
  const isVec = (t) => t === "float2" || t === "float3" || t === "float4";
  const isList = (t) => t.endsWith("]") || isVec(t) || t === "float4x4"; // arrays, and grids such as "float[,]"
  const isGrid = (t) => t.endsWith(",]") || t === "float4x4";
  const elemType = (t) => (isVec(t) ? "float" : t === "float4x4" ? "float[]" : isGrid(t) ? t.slice(0, -2) + "]" : t.slice(0, -2)); // a row, for a grid
  const sizeOf = (t) => (t === "float3" || t === "float4" ? 16 : 8); // in an archetype or array
  const placed = new Map();
  function places(type) { // of the fields of an archetype, and the end
    if (!placed.has(type)) {
      let at = 0;
      placed.set(type, [...types.archetypes[type].map(([, t]) => (at += sizeOf(t)) - sizeOf(t)), at]);
    }
    return placed.get(type);
  }
  const small = { float: Float32Array, half: Float32Array, int: Int32Array, byte: Uint8Array, tiny: Int8Array };
  const isNumber = (t) => t === "number" || Object.hasOwn(small, t);
  // A list of small numbers is a typed array in JavaScript, or { shape, data } for a grid.
  const baseOf = (t) => (t === "float4x4" ? "float" : t.slice(0, t.indexOf("[")));
  const packed = (t) => small[baseOf(t)];
  const isPacked = (t) => /^((float|half|int|byte|tiny)\[,*\]|float4x4)$/.test(t);
  const stored = (t) => (baseOf(t) === "half" ? Uint16Array : packed(t)); // how the program has them

  const isRunes = (type) => Object.hasOwn(types.runes, type);

  const kindOf = new WeakMap(); // which archetype of a spirit something is; see compiler/spirits.go

  // "seen" holds the archetypes already copied in this call, by address. It keeps
  // one archetype one object, and ends cycles.
  function lift(value, type, seen = new Map()) {
    if (staleOnCard) look(type);
    if (type.endsWith("?")) return value === 0 ? null : lift(value, type.slice(0, -1), seen);
    if (types.spirits?.includes(type)) type = types.kinds[view().getUint32((value >>> 0) - 8, true) - 1];
    if (type === "boolean") return value !== 0;
    if (type === "string") {
      const ptr = value >>> 0;
      const units = new Uint16Array(wasm.memory.buffer, ptr + 4, view().getUint32(ptr, true));
      let s = "";
      for (let i = 0; i < units.length; i += 8192) {
        s += String.fromCharCode(...units.subarray(i, i + 8192));
      }
      return s;
    }
    if (isVec(type)) return Array.from(new Float32Array(wasm.memory.buffer, value >>> 0, Number(type.at(-1))));
    if (isPacked(type)) {
      const ptr = value >>> 0;
      const mem = view();
      const raw = new (stored(type))(wasm.memory.buffer, mem.getUint32(ptr + 8, true), mem.getUint32(ptr, true));
      const data = baseOf(type) === "half" ? Float32Array.from(raw, fromHalf) : raw.slice();
      if (!isGrid(type)) return data;
      return { shape: Array.from({ length: rankOf(type) }, (_, i) => mem.getUint32(ptr + 12 + i * 4, true)), data };
    }
    if (isList(type)) {
      const ptr = value >>> 0;
      const mem = view();
      const data = mem.getUint32(ptr + 8, true);
      const elem = elemType(type), size = sizeOf(elem);
      return Array.from({ length: mem.getUint32(ptr, true) }, (_, i) =>
        elem === "number" ? mem.getFloat64(data + i * 8, true) : lift(read(data + i * size, elem), elem, seen));
    }
    if (isNumber(type) || type === "void") return value;
    if (isRunes(type)) return types.runes[type][value];
    const ptr = value >>> 0;
    let archetype = seen.get(ptr);
    if (!archetype) {
      seen.set(ptr, archetype = {});
      if (types.kinds?.includes(type)) kindOf.set(archetype, type);
      const mem = view(), at = places(type);
      types.archetypes[type].forEach(([name, t], i) => {
        const p = ptr + at[i];
        archetype[name] = isNumber(t) ? mem.getFloat64(p, true) : lift(isVec(t) ? p : mem.getInt32(p, true), t, seen);
      });
    }
    return archetype;
  }

  // For chants with @gpu; see "Lists on the graphics card".
  let cardLists = [];
  let staleOnCard = 0; // kinds of which the card has something newer
  let cardLost = false;
  let copied = 0; // ms that copying back has taken
  const kindsOf = new Map(); // the kinds in a value of each type

  // Here "seen" holds the address of each object, for each type it was used as.
  function lower(value, type, seen = new Map()) {
    if (type === "boolean") return value ? 1 : 0;
    if (type === "string") {
      const s = String(value);
      const ptr = wasm.$alloc(4 + s.length * 2) >>> 0;
      view().setUint32(ptr, s.length, true);
      const units = new Uint16Array(wasm.memory.buffer, ptr + 4, s.length);
      for (let i = 0; i < s.length; i++) units[i] = s.charCodeAt(i);
      return ptr;
    }
    if (isVec(type)) {
      const parts = checked(Array.from(value, Number), type);
      const ptr = wasm.$alloc(16) >>> 0;
      new Float32Array(wasm.memory.buffer, ptr, parts.length).set(parts);
      return ptr;
    }
    if (isPacked(type)) {
      const { shape, data: items } = isGrid(type) ? toGrid(value, type) : { shape: [], data: toData(value, type) };
      const ptr = wasm.$alloc(12 + shape.length * 4) >>> 0;
      const data = wasm.$alloc(items.length * stored(type).BYTES_PER_ELEMENT) >>> 0;
      new Uint32Array(wasm.memory.buffer, ptr, 3 + shape.length).set([items.length, items.length, data, ...shape]);
      const to = new (stored(type))(wasm.memory.buffer, data, items.length);
      if (baseOf(type) === "half") items.forEach((x, i) => (to[i] = toHalf(x)));
      else to.set(items);
      return ptr;
    }
    if (isList(type)) {
      const elem = elemType(type), size = sizeOf(elem);
      const items = Array.from(value, (v) => lower(v, elem, seen)); // may allocate, so do it first
      const ptr = wasm.$alloc(12) >>> 0;
      const data = wasm.$alloc(items.length * size) >>> 0;
      const mem = view();
      mem.setUint32(ptr, items.length, true);
      mem.setUint32(ptr + 4, items.length, true);
      mem.setUint32(ptr + 8, data, true);
      items.forEach((v, i) => (elem === "number" ? mem.setFloat64(data + i * 8, v, true) : write(data + i * size, v, elem)));
      return ptr;
    }
    if (type === "number") return Number(value);
    if (isNumber(type)) return fit(Number(value), type);
    if (type === "void") return undefined;
    if (!isRunes(type)) return lowerArchetype(value, type, seen);
    const index = types.runes[type].indexOf(value);
    if (index < 0) throw new TypeError(`"${value}" is not one of the ${type} runes (${types.runes[type].join(", ")})`);
    return index;
  }

  // ---- Artifacts ----
  //
  // Outside, an artifact is a File. Its bytes can only be read by waiting, so that
  // happens before they are needed: "files" has those for the current call.

  let files = new Map();
  const holding = new Map();
  function holdsArtifacts(type) {
    const reaches = (t, seen) => {
      while (isList(t)) t = elemType(t);
      if (t === "artifact") return Object.hasOwn(types.archetypes, t);
      if (seen.has(t) || !Object.hasOwn(types.archetypes, t)) return false;
      seen.add(t);
      return types.archetypes[t].some(([, u]) => reaches(u, seen));
    };
    if (!holding.has(type)) holding.set(type, reaches(type, new Set()));
    return holding.get(type);
  }

  async function readFiles(values, itsTypes) {
    const found = new Map(), seen = new Map();
    const look = (value, type) => {
      if (value === null || typeof value !== "object" || !holdsArtifacts(type)) return;
      if (isList(type)) return Array.from(value).forEach((v) => look(v, elemType(type)));
      if (type === "artifact") {
        if (value instanceof Blob) found.set(value, null);
        return;
      }
      if (!seen.has(type)) seen.set(type, new Set());
      if (seen.get(type).has(value)) return;
      seen.get(type).add(value);
      for (const [name, t] of types.archetypes[type]) look(value[name], t);
    };
    values.forEach((v, i) => look(v, itsTypes[i]));
    await Promise.all(Array.from(found.keys(), async (file) => found.set(file, new Uint8Array(await file.arrayBuffer()))));
    return found;
  }

  function withFiles(read, fn) {
    const before = files;
    files = read;
    try {
      return fn();
    } finally {
      files = before;
    }
  }

  // outside makes Files of the artifacts in a lifted value.
  function outside(value, type, seen = new Map()) {
    if (!holdsArtifacts(type)) return value;
    if (isList(type)) return value.map((v) => outside(v, elemType(type), seen));
    if (seen.has(value)) return seen.get(value);
    if (type === "artifact") {
      const file = new File([value.bytes], value.name, { type: value.type });
      seen.set(value, file);
      return file;
    }
    seen.set(value, value);
    for (const [name, t] of types.archetypes[type]) value[name] = outside(value[name], t, seen);
    return value;
  }

  function insideOf(value) {
    if (value instanceof Blob) {
      const bytes = files.get(value);
      if (!bytes) throw new TypeError("a File can only be read by waiting: summon this ritual as distant, or give { name, type, bytes }");
      return { name: value.name ?? "", type: value.type, bytes };
    }
    return { type: "", ...value };
  }

  function lowerArchetype(value, type, seen) {
    if (value === null || typeof value !== "object") throw new TypeError(`expected ${type === "artifact" ? "an artifact" : `a ${type} archetype`}, got ${value}`);
    if (!seen.has(type)) seen.set(type, new Map());
    const made = seen.get(type);
    if (made.has(value)) return made.get(value);
    const fields = types.archetypes[type], at = places(type);
    const ptr = wasm.$alloc(at.at(-1)) >>> 0;
    made.set(value, ptr);
    if (type === "artifact") value = insideOf(value);
    fields.forEach(([name, t], i) => {
      if (value[name] === undefined) throw new TypeError(`this ${type} is missing '${name}'`);
      write(ptr + at[i], lower(value[name], t, seen), t);
    });
    return ptr;
  }

  // ---- Vectors and matrices ----

  const rankOf = (type) => (type === "float4x4" ? 2 : type.split(",").length);

  // checked makes sure that a small vector or float4x4 has the right size.
  function checked(value, type) {
    if (isVec(type) && value.length !== Number(type.at(-1))) throw new TypeError(`a ${type} has ${type.at(-1)} numbers, got ${value.length}`);
    if (type === "float4x4" && (value.shape[0] !== 4 || value.shape[1] !== 4)) throw new TypeError("a float4x4 has 4 rows with 4 numbers each");
    return value;
  }

  // toHalf returns the bits of the closest 16-bit float, as a program does it.
  const bits = new Uint32Array(1), float = new Float32Array(bits.buffer);
  function toHalf(x) {
    float[0] = x;
    const w = bits[0];
    const up = Math.fround(Math.fround(Math.abs(float[0]) * 2 ** 112) * 2 ** -110);
    bits[0] = (Math.max((w << 1 & 0xff000000) >>> 0, 0x71000000) >>> 1) + 0x07800000;
    float[0] += up;
    const h = Number.isNaN(up) ? 0x7e00 : (bits[0] >>> 13 & 0x7c00) + (bits[0] & 0xfff);
    return w >>> 16 & 0x8000 | h;
  }
  function fromHalf(h) {
    const e = h >> 10 & 31, m = h & 1023;
    const x = e === 31 ? (m ? NaN : Infinity) : e ? (1 + m / 1024) * 2 ** (e - 15) : m * 2 ** -24;
    return h & 0x8000 ? -x : x;
  }

  // fit rounds a number to what the type can hold.
  function fit(x, type) {
    if (type === "float") return Math.fround(x);
    if (type === "half") return fromHalf(toHalf(x));
    if (type === "int") return x | 0;
    if (type === "byte") return x & 255;
    if (type === "tiny") return x << 24 >> 24;
    return x;
  }

  function toData(value, type) {
    if (ArrayBuffer.isView(value) && !(value instanceof DataView)) return value;
    return (packed(type)).from(value, Number);
  }

  // toGrid accepts { shape, data }, and arrays of rows.
  function toGrid(value, type) {
    if (Array.isArray(value)) {
      const row = elemType(type);
      return stack(value.map((v) => (isGrid(row) ? toGrid(v, row) : toData(v, row))), type);
    }
    const { shape, data } = value ?? {};
    if (shape?.length !== rankOf(type) || !Array.from(shape).every((n) => Number.isInteger(n) && n >= 0)
      || Array.from(shape).reduce((a, b) => a * b, 1) !== data?.length) {
      throw new TypeError(`expected ${type}: { shape, data } or an array of rows`);
    }
    return checked({ shape: Array.from(shape), data: toData(data, type) }, type);
  }

  // stack makes one grid of rows, which are data or smaller grids.
  function stack(rows, type) {
    const shape = (row) => row.shape ?? [row.length];
    const first = rows.length ? shape(rows[0]) : Array(rankOf(type) - 1).fill(0);
    const size = first.reduce((a, b) => a * b, 1);
    const data = new (packed(type))(rows.length * size);
    rows.forEach((row, i) => {
      if (shape(row).some((n, j) => n !== first[j])) throw new TypeError("all rows must be as long as the first");
      data.set(row.data ?? row, i * size);
    });
    return checked({ shape: [rows.length, ...first], data }, type);
  }

  // items gives the elements of a lifted list; those of a grid are its rows.
  function items(value, type) {
    if (!isGrid(type)) return Array.isArray(value) ? value : Array.from(value);
    const [count, ...shape] = value.shape;
    const size = shape.reduce((a, b) => a * b, 1);
    return Array.from({ length: count }, (_, i) => {
      const data = value.data.subarray(i * size, (i + 1) * size);
      return shape.length === 1 ? data : { shape, data };
    });
  }

  // short leaves out the digits of a float or half that only come from rounding.
  function short(x, type) {
    if (type === "half" && Number.isInteger(x)) return x;
    for (let digits = 1; digits <= 9 && Number.isFinite(x); digits++) {
      const y = Number(x.toPrecision(digits));
      if (fit(y, type) === x) return y;
    }
    return x;
  }

  // plain makes arrays and short numbers of a lifted value, for the formats.
  const special = new Map();
  function isSpecial(type) { // whether there is anything to do
    const reaches = (t, seen) => {
      if (t === "float" || t === "half" || isPacked(t)) return true;
      if (seen.has(t)) return false;
      seen.add(t);
      const parts = isList(t) ? [elemType(t)] : (Object.hasOwn(types.archetypes, t) ? types.archetypes[t] : []).map(([, u]) => u);
      return parts.some((u) => reaches(u, seen));
    };
    if (!special.has(type)) special.set(type, reaches(type, new Set()));
    return special.get(type);
  }
  function plain(value, type, format, around = []) {
    if (type === "float" || type === "half") return short(value, type);
    if (!isSpecial(type)) return value;
    if (isList(type)) return items(value, type).map((v) => plain(v, elemType(type), format, around));
    if (around.includes(value)) throw new TypeError(`this archetype contains itself, so it cannot become ${format}`);
    return Object.fromEntries(types.archetypes[type].map(([name, t]) => [name, plain(value[name], t, format, [...around, value])]));
  }

  // words writes a lifted value the way `${value}` shows it: an archetype as its name,
  // and then its fields like TOML. Unlike TOML, that works for everything: void, spirits,
  // tomes, and archetypes that contain themselves. host/words.go does the same.
  function words(value, type) {
    const nameOf = (v, t) => kindOf.get(v) ?? t.replace(/\?$/, "");
    const hasFields = (v, t) => {
      if (v === null || typeof v !== "object") return false;
      const name = nameOf(v, t);
      return Object.hasOwn(types.archetypes, name) && name !== "artifact" && !name.startsWith("tome<");
    };
    const key = (name) => (/^[\w-]+$/.test(name) ? name : JSON.stringify(name));
    const inline = (v, t, outer) => {
      if (v === null) return "void";
      t = t.replace(/\?$/, "");
      if (isList(t)) return `[${items(v, t).map((x) => inline(x, elemType(t), outer)).join(", ")}]`;
      if (typeof v === "number") return Number.isNaN(v) ? "nan" : Number.isFinite(v) ? text(v, t) : v < 0 ? "-inf" : "inf";
      if (typeof v === "string") return JSON.stringify(v);
      if (typeof v !== "object") return String(v);
      if (t === "artifact") return JSON.stringify(text(v, t));
      const name = nameOf(v, t);
      const kind = name === t ? "" : name + " ";
      if (outer.includes(v)) return kind + "{ ... }"; // it contains itself
      const fields = types.archetypes[name], inner = [...outer, v];
      const parts = hasFields(v, t) ? fields.map(([k, u]) => [k, v[k], u])
        : v.keys.map((k, i) => [text(k, elemType(fields[0][1])), v.values[i], elemType(fields[1][1])]);
      return kind + (parts.length ? `{ ${parts.map(([k, x, u]) => `${key(k)} = ${inline(x, u, inner)}`).join(", ")} }` : "{}");
    };
    const section = (archetype, name, path, outer) => {
      const inner = [...outer, archetype];
      const isSection = (v, t) => hasFields(v, t) && !inner.includes(v);
      let out = "", later = "";
      const add = (header, v, t, at) => {
        const kind = nameOf(v, t);
        later += `\n\n${header}${kind === t.replace(/\?$/, "") ? "" : " # " + kind}${section(v, kind, at + ".", inner)}`;
      };
      for (const [k, t] of types.archetypes[name]) {
        const v = archetype[k], at = path + key(k);
        if (isSection(v, t)) add(`[${at}]`, v, t, at);
        else if (Array.isArray(v) && v.length && v.every((x) => isSection(x, elemType(t)))) for (const x of v) add(`[[${at}]]`, x, elemType(t), at);
        else out += `\n${key(k)} = ${inline(v, t, inner)}`;
      }
      return out + later;
    };
    return hasFields(value, type) ? nameOf(value, type) + section(value, nameOf(value, type), "", []) : text(value, type);
  }

  // text writes a lifted value on one line, the way console.log shows it. "outer" holds
  // the archetypes around it.
  function text(value, type, outer = []) {
    if (value === null) return "void";
    type = kindOf.get(value) ?? type.replace(/\?$/, "");
    if (isList(type)) {
      const list = items(value, type).map((v) => text(v, elemType(type), outer));
      return outer.length ? `[${list.join(", ")}]` : list.join(isGrid(type) ? "\n" : ",");
    }
    if (type === "float" || type === "half") return String(short(value, type));
    if (type === "string" && outer.length) return JSON.stringify(value);
    if (!Object.hasOwn(types.archetypes, type)) return String(value);
    if (type === "artifact") return `${value.name} (${value.type || "unknown type"}, ${value.bytes.length} bytes)`;
    if (outer.includes(value)) return `${type} { ... }`; // it contains itself
    const inner = [...outer, value];
    if (type.startsWith("tome<")) {
      const [keys, values] = types.archetypes[type];
      const entries = value.keys.map((k, i) => `${text(k, elemType(keys[1]), inner)}: ${text(value.values[i], elemType(values[1]), inner)}`);
      return entries.length ? `{ ${entries.join(", ")} }` : "{}";
    }
    return `${type} { ${types.archetypes[type].map(([name, t]) => `${name}: ${text(value[name], t, inner)}`).join(", ")} }`;
  }

  // fromJSON checks that a parsed value is a "type", and leaves out what does
  // not belong to it. The messages are the same as in host/json.go.
  function fromJSON(value, type, path = "", depth = 0) {
    const where = path && path + ": ";
    if (depth > 1000) throw new Error("this is nested too deeply");
    if (typeof value === type) return value;
    if (typeof value === "number" && isNumber(type)) {
      const [low, high] = { int: [-2147483648, 2147483647], byte: [0, 255], tiny: [-128, 127] }[type] ?? [];
      if (high && !(Number.isInteger(value) && value >= low && value <= high)) {
        throw new Error(`${where}expected ${type === "int" ? "an" : "a"} ${type} (${low} to ${high})`);
      }
      return value;
    }
    if (Array.isArray(value) && isList(type)) {
      const list = value.map((v, i) => fromJSON(v, elemType(type), `${path}[${i}]`, depth + 1));
      try {
        return isGrid(type) ? stack(list, type) : checked(list, type);
      } catch (err) {
        throw new Error(where + err.message);
      }
    }
    const isObject = value !== null && typeof value === "object" && !Array.isArray(value);
    if (typeof value === "string" && isRunes(type)) {
      if (types.runes[type].includes(value)) return value;
      throw new Error(`${where}expected one of the ${type} runes (${types.runes[type].join(", ")})`);
    }
    if (isObject && Object.hasOwn(types.archetypes, type)) {
      const archetype = {};
      for (const [name, t] of types.archetypes[type]) {
        if (!Object.hasOwn(value, name)) throw new Error(`${where}'${name}' is missing`);
        archetype[name] = fromJSON(value[name], t, path ? `${path}.${name}` : name, depth + 1);
      }
      return archetype;
    }
    const kind = value === null ? "null" : isObject ? "an archetype" : Array.isArray(value) ? "an array"
      : { number: "a number", string: "words", boolean: "a thuth" }[typeof value];
    const want = type.replace("string", "words").replace("boolean", "thuth");
    throw new Error(`${where}expected ${want}, got ${kind}`);
  }

  function parseJSON(text, type) {
    let value;
    try {
      value = JSON.parse(text);
    } catch {
      throw new Error("this is not JSON");
    }
    return fromJSON(value, type);
  }

  function toJSON(value, type) {
    try {
      return JSON.stringify(plain(value, type, "JSON"));
    } catch (err) {
      if (err instanceof TypeError) throw new TypeError("this archetype contains itself, so it cannot become JSON");
      throw err;
    }
  }

  // ---- Rituals that wait or falter; the addresses match waiting.go ----

  const FAULT = 16, WHY = 24;
  const PARENT = 8, STATUS = 12, RESULT = 16, REASON = 24;
  const DONE = 1, FALTERED = 2;
  const read = (ptr, type) => (isNumber(type) ? view().getFloat64(ptr, true) : isVec(type) ? ptr : view().getInt32(ptr, true));
  const write = (ptr, value, type) => {
    if (isNumber(type)) view().setFloat64(ptr, value, true);
    else if (isVec(type)) new Uint8Array(wasm.memory.buffer).copyWithin(ptr, value, value + sizeOf(type));
    else if (type !== "void") view().setInt32(ptr, value, true);
  };

  // falter makes an error from the reason at the given address.
  function falter(ptr, type) {
    const reason = lift(read(ptr, type), type);
    const err = new Error(text(reason, type));
    err.name = "Falter";
    err.reason = outside(reason, type);
    return err;
  }

  // reasonOf turns an error thrown by JavaScript into a reason to falter, if
  // the ritual was declared to falter with something that fits.
  function reasonOf(err, type) {
    if (!type || err?.name === "Doom") throw err;
    const reason = err?.name === "Falter" ? err.reason : type === "string" ? String(err?.message ?? err) : err;
    if ((type === "number" || type === "boolean") && typeof reason !== type) throw err;
    try {
      return lower(reason, type);
    } catch {
      throw err;
    }
  }

  // ---- Memory ----
  //
  // While nothing runs, everything that the program can still reach is found
  // through its global variables and the frames of rituals that wait. That is
  // copied to the start of the heap, and the rest is free. Objects have no
  // headers; the static types tell what they look like.

  let heapStart, heapLimit;
  const leaves = new Set(); // { ptr } of the leaves that JavaScript has yet to complete
  const layouts = new Map();

  // layout describes what a pointer of the given type refers to; it is null
  // for types that are not pointers.
  function layout(type) {
    type = type.replace(/\?$/, "");
    if (layouts.has(type)) return layouts.get(type);
    const isArray = isList(type) && !isVec(type);
    const fields = Object.hasOwn(types.archetypes, type) ? types.archetypes[type] : null;
    const result = types.spirits?.includes(type) ? { kinds: types.kinds.map((_, i) => () => layout(types.kinds[i])) } : isArray || fields || type === "string" || type === "$frame" ? { type } : null;
    layouts.set(type, result); // before looking at the parts, which may refer to it
    if (isArray) {
      result.elem = isPacked(type) ? null : layout(elemType(type));
      result.header = isGrid(type) ? Math.ceil((3 + rankOf(type)) / 2) * 2 : 3;
      const size = isPacked(type) ? stored(type).BYTES_PER_ELEMENT : sizeOf(elemType(type));
      result.words = (count) => Math.ceil((count * size) / 4);
    }
    if (fields) {
      const at = places(type);
      result.size = Math.max(at.at(-1), 8) / 4;
      result.before = types.kinds?.includes(type) ? 2 : 0; // for its tag
      result.refs = fields.map(([, t], i) => [at[i] / 4, layout(t)]).filter(([, l]) => l);
    }
    return result;
  }
  const frames = {};
  for (const [id, f] of Object.entries(types.frames)) {
    frames[id] = {
      size: 8 + f.vars * 2,
      refs: (f.refs ?? []).map(([i, t]) => [8 + i * 2, layout(t)]),
      result: layout(f.result),
      falters: layout(f.falters),
    };
  }
  const FRAME = layout("$frame");

  function collect() {
    const heap = wasm["$.0"];
    const top = heap.value >>> 0;
    if (top < heapLimit) return;
    fetchCard(0, -1); // lists are about to move
    // Positions below count 32-bit words from the start of the heap.
    new Uint32Array(wasm.memory.buffer, REGION, 2).fill(0); // no loop is running
    const old = new Uint32Array(wasm.memory.buffer, heapStart, (top - heapStart) / 4);
    const out = new Uint32Array(old.length);
    const moved = new Uint8Array(old.length / 2); // then the first word is the new address
    const todo = []; // position in "out" and layout of objects whose pointers are still old
    let end = 0;

    const copy = (from, count, room = count) => {
      const to = end;
      for (let i = 0; i < count; i++) out[to + i] = old[from + i];
      end += room + (room & 1);
      return to;
    };
    const move = (ptr, l) => {
      if (ptr < heapStart) return ptr; // null or a literal
      const at = (ptr - heapStart) / 4;
      if (moved[at >> 1]) return old[at];
      if (l.kinds) l = l.kinds[old[at - 2] - 1]();
      let to;
      if (l.elem !== undefined) {
        const length = old[at];
        const room = Math.min(old[at + 1], Math.max(length * 2, 4));
        const data = (old[at + 2] - heapStart) / 4;
        to = copy(at, l.header);
        out[to + 1] = room;
        out[to + 2] = heapStart + copy(data, l.words(length), l.words(room)) * 4;
        if (l.elem) todo.push(to, l);
      } else if (l === FRAME) {
        // Nobody needs the variables of a ritual that has ended.
        to = copy(at, old[at + STATUS / 4] === 0 ? frames[old[at] | 0].size : 8);
        todo.push(to, l);
      } else if (l.refs) {
        to = copy(at - l.before, l.size + l.before) + l.before;
        if (l.refs.length) todo.push(to, l);
      } else {
        to = copy(at, 1 + ((old[at] + 1) >> 1));
      }
      moved[at >> 1] = 1;
      return old[at] = heapStart + to * 4;
    };
    const fix = (at, l) => { out[at] = move(out[at], l); };

    for (const [index, type] of types.globals) {
      const g = wasm["$." + index];
      g.value = move(g.value >>> 0, layout(type));
    }
    const waiting = [...roots];
    roots.clear();
    for (const [frame, root] of waiting) roots.set(move(frame, FRAME), root);
    while (todo.length) {
      const l = todo.pop(), at = todo.pop();
      if (l.elem) {
        const data = (out[at + 2] - heapStart) / 4;
        for (let i = 0; i < out[at]; i++) fix(data + i * 2, l.elem);
      } else if (l === FRAME) {
        const frame = frames[out[at] | 0], status = out[at + STATUS / 4];
        fix(at + PARENT / 4, FRAME);
        if (status === 0) for (const [i, t] of frame.refs) fix(at + i, t);
        else if (status === DONE && frame.result) fix(at + RESULT / 4, frame.result);
        else if (status === FALTERED && frame.falters) fix(at + REASON / 4, frame.falters);
      } else {
        for (const [i, t] of l.refs) fix(at + i, t);
      }
    }
    for (const leaf of leaves) {
      const at = (leaf.ptr - heapStart) / 4;
      if (moved[at >> 1]) leaf.ptr = old[at];
      else leaves.delete(leaf); // its ritual is gone
    }

    old.set(out.subarray(0, end));
    old.fill(0, end);
    heap.value = heapStart + end * 4;
    heapLimit = minHeap && heapStart + end * 4 + Math.max(minHeap, end * 4);
  }

  // mirror copies what a pointer refers to, with everything in it. What was the same
  // before is the same in the copy, so an archetype may contain itself. Words are not
  // copied, because nothing can change them. host/mirror.go does the same.
  function mirror(ptr, type) {
    const copies = new Map();
    const todo = [];
    const block = (from, size, room = size) => {
      const to = wasm.$alloc(room) >>> 0; // may grow the memory
      new Uint8Array(wasm.memory.buffer).copyWithin(to, from, from + size);
      return to;
    };
    const copy = (ptr, l) => {
      if (!ptr || !l || !(l.kinds || l.refs || l.elem !== undefined)) return ptr;
      if (copies.has(ptr)) return copies.get(ptr);
      if (l.kinds) l = l.kinds[view().getUint32(ptr - 8, true) - 1]();
      let to;
      if (l.refs) to = block(ptr - l.before * 4, (l.size + l.before) * 4) + l.before * 4;
      else {
        const length = view().getUint32(ptr, true);
        to = block(ptr, l.header * 4);
        const data = block(view().getUint32(ptr + 8, true), l.words(length) * 4);
        view().setUint32(to + 4, length, true);
        view().setUint32(to + 8, data, true);
      }
      copies.set(ptr, to);
      if (l.elem || l.refs?.length) todo.push([to, l]);
      return to;
    };
    const result = copy(ptr, layout(type));
    const fix = (at, l) => {
      const to = copy(view().getUint32(at, true), l);
      view().setUint32(at, to, true);
    };
    while (todo.length) {
      const [at, l] = todo.pop();
      if (l.refs) for (const [i, t] of l.refs) fix(at + i * 4, t);
      else {
        const length = view().getUint32(at, true), data = view().getUint32(at + 8, true);
        for (let i = 0; i < length; i++) fix(data + i * 8, l.elem);
      }
    }
    return result;
  }

  // Loops may free memory too; see regions.go. pin keeps what is there now, because
  // others may refer to it.
  const REGION = 48;
  function pin() {
    const mem = view();
    for (let r = mem.getUint32(REGION, true); r; r = mem.getUint32(r, true)) mem.setUint32(r + 4, wasm["$.0"].value, true);
  }

  // ---- Turns; see waiting.go ----

  let depth = 0; // of calls into the module
  let since = 0; // when the innermost one began, or had its last turn
  let active; // the root that the innermost run is for
  let upset = false; // an error may have interrupted curses
  const CURRENT = 44, BUSY = 24;

  function busy(frame, n) {
    const mem = view();
    for (; frame; frame = mem.getUint32(frame + PARENT, true)) {
      mem.setInt32(frame + BUSY, mem.getInt32(frame + BUSY, true) + n, true);
    }
  }

  // enter runs fn, which calls into the module. What is running already must
  // stay as it is meanwhile.
  function enter(fn) {
    const deadline = wasm.$deadline(Infinity); // not that of the ritual that is running
    const below = view().getUint32(CURRENT, true);
    busy(below, 1);
    view().setUint32(CURRENT, 0, true);
    depth++;
    since = performance.now();
    try {
      return fn();
    } catch (err) {
      upset = true;
      throw err;
    } finally {
      if (depth > 1) fetchCard(0, -1); // the ritual underneath may be in the middle of using a list
      view().setUint32(CURRENT, below, true);
      busy(below, -1);
      if (upset && depth === 1) {
        upset = false;
        wasm.$calm(); // curses that were running are not anymore
      }
      depth--;
      wasm.$deadline(deadline);
    }
  }

  const timers = []; // { due, leaf }, in that order

  function slumber(ms, leaf) {
    const timer = { due: performance.now() + (ms >= 1 ? Math.trunc(ms) : 1), leaf };
    let i = timers.length;
    while (i > 0 && timers[i - 1].due > timer.due) i--;
    timers.splice(i, 0, timer);
    setTimeout(() => wake(timer), ms);
  }

  // wake ends a slumber, unless a calculation has made room for it before.
  function wake(timer) {
    const i = timers.indexOf(timer);
    if (i < 0) return;
    timers.splice(i, 1);
    settle(timer.leaf, () => DONE);
  }

  // turn runs rituals whose slumber is over in the middle of a calculation.
  function turn() {
    const now = performance.now();
    if (now - since < 10 || depth >= 50 || !(timers[0]?.due <= now)) return now;
    const root = active;
    while (timers[0]?.due <= now) wake(timers[0]);
    pin();
    since = performance.now();
    if (root && Object.hasOwn(root, "error")) throw root.error; // they belong together, so this ends as well
    return since;
  }

  const roots = new Map(); // frames that JavaScript waits for

  // run calls into the module on behalf of a root. If that fails, so does the root.
  function run(root, fn) {
    const outer = active;
    active = roots.get(root);
    try {
      enter(fn);
    } catch (err) {
      const waiting = roots.get(root);
      roots.delete(root);
      if (waiting) {
        waiting.error = err;
        waiting.reject(err);
      }
    }
    active = outer;
    if (depth === 0) collect();
  }

  const start = (frame, sig) => new Promise((resolve, reject) => {
    roots.set(frame, { resolve, reject, sig });
    run(frame, () => wasm.$run(frame));
  });

  function hold(ptr) {
    const leaf = { ptr: ptr >>> 0 };
    leaves.add(leaf);
    return leaf;
  }

  // settle completes a leaf, unless nobody waits for it anymore.
  function settle(held, complete) {
    if (!leaves.delete(held)) return;
    const leaf = held.ptr;
    const mem = view();
    let root = leaf;
    while (mem.getUint32(root + PARENT, true)) root = mem.getUint32(root + PARENT, true);
    if (mem.getInt32(leaf + STATUS, true) !== 0 || !roots.has(root)) return;
    run(root, () => {
      view().setInt32(leaf + STATUS, complete(leaf), true);
      wasm.$run(view().getUint32(leaf + PARENT, true));
    });
  }

  // parsed stores the value that fn makes of a text, or falters.
  function parsed(type, fn) {
    let value;
    try {
      value = fn(type);
    } catch (err) {
      write(WHY, lower(err.message, "string"), "string");
      view().setInt32(FAULT, 1, true);
      return 0;
    }
    const bits = lower(value, type);
    const slot = wasm.$alloc(16) >>> 0;
    write(slot, bits, type);
    return slot;
  }

  const env = {
    slumber: (ms, ptr) => slumber(ms, hold(ptr)),
    now: () => performance.now(),
    turn,
    done: (frame) => {
      const { resolve, reject, sig } = roots.get(frame);
      roots.delete(frame);
      if (view().getInt32(frame + STATUS, true) === FALTERED) reject(falter(frame + REASON, sig.falters));
      else resolve(sig.result === "void" ? undefined : outside(lift(read(frame + RESULT, sig.result), sig.result), sig.result));
    },
    log: (ptr) => log(lift(ptr, "string")),
    num_to_str: (x) => lower(String(x), "string"),
    val_to_str: (ptr, index) => lower(text(lift(ptr, types.texts[index]), types.texts[index]), "string"),
    to_words: (ptr, index) => lower(words(lift(ptr, types.texts[index]), types.texts[index]), "string"),
    str_to_num: (ptr) => Number(lift(ptr, "string")),
    split: (ptr, by) => lower(lift(ptr, "string").split(lift(by, "string")), "string[]"),
    to_json: (ptr, index) => lower(toJSON(lift(read(ptr, types.texts[index]), types.texts[index]), types.texts[index]), "string"),
    parse_json: (ptr, index) => parsed(types.texts[index], (type) => parseJSON(lift(ptr, "string"), type)),
    parse_hex: (ptr, index) => parsed(types.texts[index], () => {
      const s = lift(ptr, "string");
      if (/[^0-9a-fA-F]/.test(s)) throw new Error("this is not hex");
      if (s.length % 2) throw new Error("hex needs two digits for every byte");
      return Uint8Array.from({ length: s.length / 2 }, (_, i) => parseInt(s.slice(i * 2, i * 2 + 2), 16));
    }),
    mirror: (ptr, index) => mirror(ptr >>> 0, types.texts[index]),
    float_to_str: (x) => lower(String(short(x, "float")), "string"),
    half_to_str: (x) => lower(String(short(x, "half")), "string"),
    cores: (...args) => (team ??= makeTeam())(...args),
    gpu: (id, done) => (types.chants && card.on ? chant(id, done) : 0),
    settle: (reads, writes) => fetchCard(reads, writes),
    behold: (list, wide) => showList(list >>> 0, wide),
    fmod: (a, b) => a % b,
    doom: (ptr) => {
      const err = new Error(lift(ptr, "string"));
      err.name = "Doom";
      throw err;
    },
    fail: (index, length) => {
      if (length === -2) throw new Error("this archetype was used before it was made");
      throw new RangeError(length < 0 ? "cannot pop: the array is empty" : `index ${index} is beyond the end (length ${length})`);
    },
  };

  for (const [name, format] of Object.entries(formats ?? {})) {
    if (format.binary) {
      env["to_" + name] = (ptr, index) => {
        const type = types.texts[index];
        return lower(format.write(lift(read(ptr, type), type), type, types, { toHalf }), "byte[]");
      };
      env["parse_" + name] = (ptr, index) => parsed(types.texts[index], (type) => format.parse(lift(ptr, "byte[]"), type, types, { fromHalf, packed }));
      continue;
    }
    env["to_" + name] = (ptr, index, by) => {
      const type = types.texts[index];
      return lower(format.write(plain(lift(read(ptr, type), type), type, name.toUpperCase()), type, types, lift(by, "string")), "string");
    };
    env["parse_" + name] = (ptr, index, by) => parsed(types.texts[index], (type) => {
      const value = format.parse(lift(ptr, "string"), type, types, lift(by, "string"));
      if (!format.typed) return fromJSON(value, type);
      return isGrid(type) ? toGrid(value, type) : value;
    });
  }

  const hostImports = {};
  for (const [name, sig] of Object.entries(types.imports)) {
    const call = (args) => {
      const fn = host[name] ?? globalThis[name]; // looked up late, so a global may be defined later
      if (typeof fn !== "function") throw new Error(`summoned ritual '${name}' was not found`);
      const seen = new Map(), given = new Map();
      return fn(...args.map((a, i) => outside(lift(a, sig.params[i], seen), sig.params[i], given)));
    };
    if (sig.waits) {
      hostImports[name] = (...args) => {
        const held = hold(args.pop());
        let read = files;
        let answer = new Promise((resolve) => resolve(call(args)));
        if (holdsArtifacts(sig.result)) {
          answer = answer.then(async (value) => {
            read = await readFiles([value], [sig.result]);
            return value;
          });
        }
        answer.then(
          (value) => settle(held, (leaf) => {
            write(leaf + RESULT, withFiles(read, () => lower(value, sig.result)), sig.result);
            return DONE;
          }),
          (err) => settle(held, (leaf) => {
            write(leaf + REASON, reasonOf(err, sig.falters), sig.falters);
            return FALTERED;
          }));
      };
      continue;
    }
    hostImports[name] = (...args) => {
      try {
        return lower(call(args), sig.result);
      } catch (err) {
        write(WHY, reasonOf(err, sig.falters), sig.falters);
        view().setInt32(FAULT, 1, true);
      }
    };
  }

  // ---- Several cores ----
  //
  // Workers wait for big multiplications of matrices. They have a small module of
  // their own, whose memory they share with this thread, and take some rows at a
  // time until none are left. Meanwhile this thread does the same.

  const [part] = WebAssembly.Module.customSections(module, "ritual-cores");
  const inNode = typeof process === "object" && !!process.versions?.node;
  if (!part || types.killable || !(inNode || globalThis.crossOriginIsolated)) cores = 1;
  else cores ??= Math.min(navigator.hardwareConcurrency, 8);
  if (!["off", "auto", "on"].includes(gpu)) throw new Error(`gpu can be "off", "auto" or "on", not "${gpu}"`);
  let card = { on: false, why: "", jobs: 0 }; // the graphics card
  const forCard = part || types.chants; // otherwise the program has nothing for it
  if (gpu !== "off" && forCard) {
    if (inNode) card.why = "Node has no WebGPU";
    else if (!globalThis.crossOriginIsolated) card.why = "the page is not cross-origin isolated";
    else if (!webgpu || types.killable) card.why = "this module was built without it";
    else card.on = true;
  }
  const partModule = part && (cores > 1 || card.on) && await WebAssembly.compile(part);
  let team, ready, shared;

  // The start of the shared memory: number of the job, next row, workers that have
  // finished it, workers that are ready, and then the arguments. For the graphics card,
  // from 11 on: number of the job, whether it is done, which chant it is, 0 for matrices, -1 to get a list back or -2 to show one,
  // how large a list can be, in bytes, and a number that grows while it works.
  function member({ module, memory, id }) {
    const JOB = 0, NEXT = 1, FINISHED = 2, READY = 3;
    const { mm } = new WebAssembly.Instance(module, { env: { memory } }).exports;
    const state = new Int32Array(memory.buffer, 0, 16);
    const work = () => {
      const [a, p, c, rows, k, cols, step] = state.subarray(4);
      for (let i; (i = Atomics.add(state, NEXT, step)) < rows;) {
        mm(a + i * k * 4, p, c + i * cols * 4, Math.min(step, rows - i), k, cols, 64 + id * 128);
      }
    };
    if (id === 0) return { state, work };
    let job = Atomics.load(state, JOB);
    Atomics.add(state, READY, 1);
    for (;;) {
      Atomics.wait(state, JOB, job);
      if (Atomics.load(state, JOB) === job) continue;
      job = Atomics.load(state, JOB);
      try {
        work();
      } finally {
        Atomics.add(state, FINISHED, 1);
      }
    }
  }

  // makeTeam returns a function that does a multiplication, or returns 0 if one
  // core has to do it: as long as the workers are starting, for example.
  function makeTeam() {
    const alone = () => 0;
    if (!(cores > 1) && !card.on) return alone;
    let memory, own;
    const started = [];
    try {
      memory = new WebAssembly.Memory({ initial: 1, maximum: 16384, shared: true });
      own = part ? member({ module: partModule, memory, id: 0 }) : { state: new Int32Array(memory.buffer, 0, 16) };
      for (let id = 1; id < cores; id++) {
        const job = { module: partModule, memory, id };
        if (inNode) {
          const { Worker } = process.getBuiltinModule("node:worker_threads");
          new Worker(`(${member})(require("node:worker_threads").workerData)`, { eval: true, workerData: job }).unref();
        } else {
          const url = URL.createObjectURL(new Blob([`onmessage = (e) => { postMessage(0); (${member})(e.data); }`], { type: "text/javascript" }));
          const worker = new Worker(url);
          started.push(new Promise((done) => (worker.onmessage = worker.onerror = done)));
          worker.postMessage(job);
        }
      }
      if (card.on) {
        const url = URL.createObjectURL(new Blob([`onmessage = (e) => (${webgpu.worker.toString().replace(/^async worker/, "async function")})(e.data);`], { type: "text/javascript" }));
        const worker = new Worker(url);
        const shown = new SharedArrayBuffer(4); // how many pictures have arrived
        card.on = false; // until it says so
        card.ready = new Promise((done) => {
          worker.onmessage = ({ data }) => {
            if (!data.picture) return done(data);
            Atomics.add(new Int32Array(shown), 0, 1);
            present(data.picture, data.number);
          };
          worker.onerror = () => done("the worker for it could not start");
        }).then((why) => { card.on = !(card.why = why); });
        worker.postMessage({ memory, shader: part && webgpu.shader, library: webgpu.chant, chants: types.chants ?? [], shown });
      }
    } catch (err) {
      card = { on: false, why: String(err), jobs: 0 };
      return alone;
    }
    const { state, work } = own;
    ready = Promise.all(started);

    // For work of about the same size, "auto" tries both twice and then takes the faster one.
    const times = new Map();
    const choose = (size) => {
      const key = Math.round(Math.log2(size) * 2);
      if (!times.has(key)) times.set(key, { card: [], cores: [] });
      const t = times.get(key);
      if (gpu === "on") return ["card", t];
      if (t.card.length < 2 || t.cores.length < 2) return [t.card.length <= t.cores.length ? "card" : "cores", t];
      return [Math.min(...t.card) < Math.min(...t.cores) ? "card" : "cores", t];
    };
    // onCard returns whether the graphics card has done the work.
    const onCard = (which = 0) => {
      Atomics.store(state, 12, 0);
      Atomics.store(state, 13, which);
      Atomics.add(state, 11, 1);
      Atomics.notify(state, 11);
      let end = performance.now() + 20000, beat = Atomics.load(state, 15);
      let done;
      while (!(done = Atomics.load(state, 12))) {
        if (beat !== Atomics.load(state, 15)) {
          beat = Atomics.load(state, 15);
          end = performance.now() + 20000;
        }
        if (performance.now() < end) continue;
        card.on = false;
        card.why = "it did not answer";
        team = alone; // the worker may still write to this memory
        return false;
      }
      if (done === 1) card.jobs += which >= 0;
      else if (done < 0) card.on = false; // otherwise it is only this chant
      return done === 1;
    };
    shared = { memory, state, onCard, base: 64 + cores * 128 };
    if (!part) return alone;
    return (a, p, c, rows, k, cols) => {
      const isTeam = Atomics.load(state, 3) >= cores - 1;
      if (!isTeam && !card.on) return 0;
      const sizes = [rows * k * 4, k * ((cols + 7) >> 3) * 32, rows * cols * 4];
      const at = [];
      let end = 64 + cores * 128;
      for (const size of sizes) {
        at.push(end);
        end = Math.ceil((end + size) / 64) * 64;
      }
      const missing = Math.ceil((end - memory.buffer.byteLength) / 65536);
      try {
        if (missing > 0) memory.grow(missing);
      } catch {
        return 0;
      }
      const from = new Uint8Array(wasm.memory.buffer), to = new Uint8Array(memory.buffer);
      to.set(from.subarray(a >>> 0, (a >>> 0) + sizes[0]), at[0]);
      to.set(from.subarray(p >>> 0, (p >>> 0) + sizes[1]), at[1]);
      to.fill(0, at[2], at[2] + sizes[2]);
      state.set([...at, rows, k, cols, Math.ceil(rows / cores / 16) * 4], 4);
      let way = "cores", tried;
      if (card.on && Math.max(...sizes) * 1.25 <= Atomics.load(state, 14)) [way, tried] = choose(rows * k * cols);
      if (!isTeam) way = "card";
      const start = performance.now();
      const finish = () => {
        if (tried?.[way].length < 2) tried[way].push(performance.now() - start);
        from.set(to.subarray(at[2], at[2] + sizes[2]), c >>> 0);
        return 1;
      };
      if (way === "card") {
        if (onCard()) return finish();
        if (!isTeam || team === alone) return 0;
      }
      Atomics.store(state, 1, 0);
      Atomics.store(state, 2, 0);
      Atomics.add(state, 0, 1);
      Atomics.notify(state, 0);
      work();
      while (Atomics.load(state, 2) < cores - 1); // they are at their last rows
      return finish();
    };
  }

  // ---- Chants on the graphics card ----
  //
  // The compiler writes a shader for a chant with @gpu; see compiler/shaders.go. Before such
  // a chant, the program puts what the shader needs into its memory and asks whether the
  // card can do the chant. If not, or if something goes wrong, nothing has changed, and the
  // program does it. The same is in host/chants.go.

  const chants = [];
  const lanesOf = (kind) => (kind === "m" ? 16 : +kind || 1);

  // With done, the program did the chant.
  function chant(id, done) {
    const st = chants[id] ??= { times: new Map(), faults: 0 };
    if (done) {
      // It made the card copy things back, which will have to go there again.
      if (st.tried?.cpu.length < 2) st.tried.cpu.push(performance.now() - st.start + copied - st.copied);
      st.tried = undefined;
      return 0;
    }
    if (st.faults >= 3) return 0;
    const info = types.chants[id];
    const count = view().getInt32(info.at + 4, true);
    if (count <= 0) return 0;
    if (gpu === "on") return chantOnCard(info, id, st, count);
    // For about as many rounds, "auto" tries both twice and then takes the faster one.
    const key = Math.round(Math.log2(count) * 2);
    if (!st.times.has(key)) st.times.set(key, { card: [], cpu: [] });
    const t = st.times.get(key);
    const unsure = t.card.length < 2 || t.cpu.length < 2;
    // The card goes first, because it only gets the lists once.
    if (unsure ? t.card.length >= 2 : Math.min(...t.cpu) <= Math.min(...t.card)) {
      st.tried = t;
      st.start = performance.now();
      st.copied = copied;
      return 0;
    }
    const start = performance.now();
    const ok = chantOnCard(info, id, st, count);
    if (!ok) t.card = [Infinity, Infinity];
    else if (t.card.length < 2) t.card.push(performance.now() - start);
    return ok;
  }

  function chantOnCard(info, id, st, count) {
    const { memory, state, onCard, base } = shared;
    const buffer = wasm.memory.buffer;
    const own = new Uint32Array(buffer);
    const word = (at) => own[at >>> 2];
    const inputs = own.slice(info.at >> 2, (info.at >> 2) + info.words);
    inputs[0] = 0;
    const lists = []; // what the card has or gets, for each of info.lists
    for (const l of info.lists) {
      const at = inputs[l.word];
      if (!at) return 0;
      const n = word(at), data = word(at + 8);
      inputs[l.word] = n;
      if (l.rank > 1) for (let d = 0; d < l.rank; d++) inputs[l.word + 1 + d] = word(at + 12 + 4 * d);
      const same = (o) => o.at === data && o.n === n && o.kind === l.kind;
      lists.push(cardLists.find(same) ?? lists.find(same) ?? newCardList(l, data, n, word));
    }
    if (!areApart(info.lists, lists)) return 0;
    for (const w of info.alone ?? []) {
      if (lists.some((l) => !l.kind && l.places.includes(inputs[w]))) return 0;
    }
    makeRoom(lists);
    const fresh = lists.filter((l, i) => !l.held && lists.indexOf(l) === i);
    const slots = new Set(cardLists.map((l) => l.slot));
    let slot = 0;
    for (const l of fresh) {
      while (slots.has(slot)) slot++;
      slots.add(l.slot = slot);
    }

    // What the worker gets: rounds, inputs, totals and their size, how many lists there are on
    // the card, and which. For each list of the chant: which it is, how large, where it is or 0
    // if the card has it, and whether it changes.
    const totals = info.totals ?? [];
    const width = totals.reduce((sum, kind) => sum + lanesOf(kind), 0);
    const job = [count, 0, 0, count * width * 4, cardLists.length, ...cardLists.map((l) => l.slot)];
    let end = base + 4 * (job.length + 4 * lists.length);
    const room = (size) => {
      const at = Math.ceil(end / 16) * 16;
      end = at + size;
      return at;
    };
    job[1] = room(info.words * 4);
    job[2] = room(job[3]);
    for (const l of fresh) l.to = room(l.size) >> 2;
    lists.forEach((l, i) => job.push(l.slot, l.size, l.held ? 0 : l.to * 4, info.lists[i].write ? 1 : 0));
    const missing = Math.ceil((end - memory.buffer.byteLength) / 65536);
    try {
      if (missing > 0) memory.grow(missing);
    } catch {
      return 0;
    }
    const sent = {
      f: new Float32Array(memory.buffer), i: new Int32Array(memory.buffer), u: new Uint32Array(memory.buffer),
    };
    sent.u.set(job, base >> 2);
    sent.u.set(inputs, job[1] >> 2);
    const mine = arraysOf(buffer);
    for (const l of fresh) toCard(l, mine, sent);
    state[4] = base;
    if (!onCard(id + 1)) {
      if (++st.faults === 3) {
        console.warn("ritual: a chant with @gpu now always runs on the processor: the graphics card could not do it, or it does something that only the processor can deal with, such as an index beyond the end or a whole number over 2 billion");
      }
      return 0;
    }
    for (const l of fresh) l.held = true;
    cardLists.push(...fresh);
    lists.forEach((l, i) => {
      const { write, writes = 0, fields = [] } = info.lists[i];
      if (!write) return;
      l.stale |= writes;
      fields.forEach(([, , changes], j) => { l.changed[j] ||= changes; });
      cardLists = cardLists.filter((m) => m === l || !overlap(l, m));
    });
    cardLists = cardLists.filter((l) => l.n); // the address of an empty one says nothing
    markCard();
    let first = job[2] >> 2;
    const last = first + count * width;
    totals.forEach((kind, i) => {
      const to = info.at - 16 * (totals.length - i);
      const from = kind === "i" ? sent.i : sent.f;
      for (let lane = 0; lane < lanesOf(kind); lane++) {
        let sum = 0;
        for (let at = first + lane; at < last; at += width) sum += from[at];
        if (kind === "i" || kind === "f") mine.d[to >> 3] = sum;
        else mine.f[(to >> 2) + lane] = sum;
      }
      first += lanesOf(kind);
    });
    return 1;
  }

  const arraysOf = (buffer) => ({
    u: new Uint32Array(buffer), i: new Int32Array(buffer), f: new Float32Array(buffer), d: new Float64Array(buffer),
    bytes: new Uint8Array(buffer), tiny: new Int8Array(buffer), half: new Uint16Array(buffer),
  });

  // areApart returns whether no two lists share something that the rounds change. Then
  // their order matters.
  function areApart(infos, lists) {
    return lists.every((l, i) => {
      const { write } = infos[i];
      if (!l.kind && write && !(l.single ||= new Set(l.places).size === l.n)) return false;
      return lists.slice(0, i).every((m, j) => !(write || infos[j].write) || !l.n || l !== m && !overlap(l, m));
    });
  }

  // ---- Lists on the graphics card ----
  //
  // What a chant has used stays there for the next one, so the memory of the program may be
  // behind. The program asks before it reads or changes such a list; see compiler/cards.go,
  // where the kinds are explained. The loader does so itself when it reads values, moves
  // them, or when rituals run in the middle of others. The same is in host/cards.go.

  function newCardList({ kind, fields = [], uses }, at, n, word) {
    const l = { kind, fields, uses, at, n, stale: 0, changed: fields.map(() => false) };
    if (kind) {
      const width = { 2: 8, 3: 16, 4: 16, w: 8, m: 8, h: 2, b: 1, t: 1 }[kind] ?? 4;
      l.lanes = kind === "3" ? 4 : lanesOf(kind);
      [l.low, l.up] = [at, at + n * width];
    } else {
      l.lanes = fields.reduce((sum, [, kind]) => sum + lanesOf(kind), 0);
      l.places = Uint32Array.from({ length: n }, (_, i) => word(at + 8 * i));
      l.single = l.places.every((p, i, all) => !i || p > all[i - 1]);
      l.low = l.places.reduce((a, b) => Math.min(a, b), Infinity);
      l.up = l.places.reduce((a, b) => Math.max(a, b), 0) + 1;
      l.apart = new WeakMap();
    }
    l.size = n * l.lanes * 4;
    return l;
  }

  // overlap returns whether two lists have something in common.
  function overlap(l, m) {
    if (!l.kind !== !m.kind || !l.n || !m.n || l.low >= m.up || m.low >= l.up) return false;
    if (l.kind) return true;
    if (!l.apart.has(m)) {
      const seen = new Set(l.places);
      l.apart.set(m, !m.places.some((p) => seen.has(p)));
    }
    return !l.apart.get(m);
  }

  function makeRoom(lists) {
    let size = 0;
    for (const l of lists) {
      if (l.held) continue;
      size += l.size;
      for (const m of cardLists) if (m.stale && overlap(l, m)) copyBack(m);
    }
    if (size && cardLists.reduce((sum, l) => sum + l.size, size) > 2 ** 29) {
      for (const l of cardLists) if (!lists.includes(l)) copyBack(l);
      cardLists = cardLists.filter((l) => lists.includes(l));
    }
    markCard();
  }

  // copyBack makes the memory as new as the card.
  function copyBack(l) {
    if (!l.stale) return;
    const start = performance.now();
    const { memory, state, onCard, base } = shared;
    const at = Math.ceil((base + 12) / 16) * 16;
    const missing = Math.ceil((at + l.size - memory.buffer.byteLength) / 65536);
    if (missing > 0) memory.grow(missing);
    new Uint32Array(memory.buffer).set([l.slot, l.size, at], base >> 2);
    state[4] = base;
    if (!onCard(-1)) {
      cardLost = true;
      throw new Error("the graphics card failed, and some results were only there");
    }
    l.to = at >> 2;
    fromCard(l, arraysOf(wasm.memory.buffer), arraysOf(memory.buffer));
    l.stale = 0;
    l.changed.fill(false);
    copied += performance.now() - start;
  }

  // fetchCard makes sure that the program can read some kinds, and change others.
  function fetchCard(reads, writes) {
    if (cardLost) throw new Error("the graphics card failed, and some results were only there");
    if (!cardLists.length) return;
    try {
      for (const l of cardLists) if (l.stale & reads || l.uses & writes) copyBack(l);
    } finally {
      cardLists = cardLists.filter((l) => l.stale || !(l.uses & writes));
      markCard();
    }
  }

  // markCard tells the program what the card has.
  function markCard() {
    staleOnCard = cardLists.reduce((all, l) => all | l.stale, 0);
    view().setInt32(types.cards.at, staleOnCard, true);
    view().setInt32(types.cards.at + 4, cardLists.reduce((all, l) => all | l.uses, 0), true);
  }

  // ---- Pictures ----
  //
  // behold() gives the pixels of a vision. If the card has them, a picture comes from there
  // a little later, without the memory of the program.

  let latest, latestNumber = 0, pictures = 0;

  // present shows a picture, unless there is a newer one already.
  function present(picture, number) {
    if (number < latestNumber) return picture.close?.();
    latest?.close?.();
    [latest, latestNumber] = [picture, number];
    behold?.(picture);
  }

  function showList(list, wide) {
    const mem = view(), n = mem.getUint32(list, true), at = mem.getUint32(list + 8, true), high = n / wide;
    const number = ++pictures;
    const l = cardLists.find((l) => l.kind === "4" && l.at === at && l.n === n);
    if (l) {
      const { memory, state, onCard, base } = shared;
      new Uint32Array(memory.buffer).set([l.slot, wide, high, number], base >> 2);
      state[4] = base;
      if (onCard(-2)) return;
      look("float4[]");
    }
    const picture = globalThis.ImageData ? new ImageData(wide, high) : { data: new Uint8ClampedArray(n * 4), width: wide, height: high };
    const from = new Float32Array(wasm.memory.buffer, at, n * 4), to = picture.data;
    for (let i = 0; i < to.length; i += 4) {
      to[i] = from[i] * 255;
      to[i + 1] = from[i + 1] * 255;
      to[i + 2] = from[i + 2] * 255;
      to[i + 3] = 255;
    }
    present(picture, number);
  }

  function showOn(canvas) {
    const context = canvas.getContext("2d");
    if (!context) throw new Error("this canvas is used in another way already");
    behold = (picture) => {
      if (canvas.width !== picture.width || canvas.height !== picture.height) [canvas.width, canvas.height] = [picture.width, picture.height];
      if (picture instanceof ImageData) context.putImageData(picture, 0, 0);
      else context.drawImage(picture, 0, 0);
    };
    if (latest) behold(latest);
  }

  // look is for a value that the loader is going to read.
  function look(type) {
    if (!kindsOf.has(type)) kindsOf.set(type, kindsIn(type, new Set()));
    if (kindsOf.get(type) & staleOnCard) fetchCard(kindsOf.get(type), 0);
  }

  function kindsIn(type, seen) {
    type = type.replace(/\?$/, "");
    if (seen.has(type)) return 0;
    seen.add(type);
    const bit = (kind) => {
      const i = types.cards.kinds.indexOf(kind);
      return i < 0 ? 0 : 1 << Math.min(i, 31);
    };
    if (types.spirits?.includes(type)) return -1;
    if (type === "float4x4") return bit("[]float");
    if (type.endsWith("]")) {
      const of = type.slice(0, type.lastIndexOf("["));
      return bit("[]" + of) | kindsIn(of, seen);
    }
    if (!Object.hasOwn(types.archetypes, type)) return 0;
    return types.archetypes[type].reduce((all, [name, t]) => all | bit(type + "." + name) | kindsIn(t, seen), 0);
  }

  function toCard(l, mine, sent) {
    let to = l.to;
    const data = (at) => mine.u[(mine.u[at >>> 2] + 8) >>> 2] >>> 2; // of a float4x4
    if (!l.kind) {
      for (const place of l.places) {
        for (const [offset, kind] of l.fields) {
          const at = place + offset;
          if (kind === "f") sent.f[to++] = mine.d[at >>> 3];
          else if (kind === "i") sent.i[to++] = mine.d[at >>> 3];
          else {
            const from = kind === "m" ? data(at) : at >>> 2;
            for (let i = 0; i < lanesOf(kind); i++) sent.u[to++] = mine.u[from + i];
          }
        }
      }
      return;
    }
    const at = l.at;
    switch (l.kind) {
      case "w": for (let i = 0; i < l.n; i++) sent.u[to++] = mine.u[(at >>> 2) + 2 * i]; break;
      case "h": for (let i = 0; i < l.n; i++) sent.f[to++] = fromHalf(mine.half[(at >>> 1) + i]); break;
      case "b": sent.u.set(mine.bytes.subarray(at, at + l.n), to); break;
      case "t": sent.i.set(mine.tiny.subarray(at, at + l.n), to); break;
      case "m":
        for (let i = 0; i < l.n; i++, to += 16) sent.u.set(mine.u.subarray(data(at + 8 * i), data(at + 8 * i) + 16), to);
        break;
      default: sent.u.set(mine.u.subarray(at >>> 2, (at >>> 2) + l.n * l.lanes), to);
    }
  }

  function fromCard(l, mine, sent) {
    let from = l.to;
    if (!l.kind) {
      for (const place of l.places) {
        for (const [i, [offset, kind]] of l.fields.entries()) {
          const at = place + offset, lanes = lanesOf(kind);
          if (l.changed[i]) {
            if (kind === "f") mine.d[at >>> 3] = sent.f[from];
            else if (kind === "i") mine.d[at >>> 3] = sent.i[from];
            else for (let i = 0; i < lanes; i++) mine.u[(at >>> 2) + i] = sent.u[from + i];
          }
          from += lanes;
        }
      }
      return;
    }
    const at = l.at;
    switch (l.kind) {
      case "w": for (let i = 0; i < l.n; i++) mine.u[(at >>> 2) + 2 * i] = sent.u[from++]; break;
      case "h": for (let i = 0; i < l.n; i++) mine.half[(at >>> 1) + i] = toHalf(sent.f[from++]); break;
      case "b": case "t": mine.bytes.set(sent.u.subarray(from, from + l.n), at); break;
      default: mine.u.set(sent.u.subarray(from, from + l.n * l.lanes), at >>> 2);
    }
  }

  // A browser cannot start workers while a ritual keeps the page busy, and one that
  // learns may do so for minutes. So they start before the program does.
  if ((cores > 1 || card.on) && !inNode) {
    team = makeTeam();
    await Promise.race([ready, new Promise((done) => setTimeout(done, 1000))]);
    if (card.ready) await Promise.race([card.ready, new Promise((done) => setTimeout(done, 5000))]);
  }
  if (gpu === "on" && forCard && !card.on) throw new Error(`no graphics card for this program: ${card.why || "it did not answer"}`);

  const instance = await WebAssembly.instantiate(module, { env, Math, host: hostImports });
  wasm = instance.exports;

  const exports = {};
  for (const [name, sig] of Object.entries(types.exports)) {
    const call = (...args) => {
      if (args.length !== sig.params.length) {
        throw new TypeError(`${name} needs ${sig.params.length} argument(s), got ${args.length}`);
      }
      const seen = new Map();
      try {
        return enter(() => {
          const result = wasm[name](...sig.params.map((t, i) => lower(args[i], t, seen)));
          if (sig.waits) {
            const promise = start(result, sig);
            pin();
            return promise;
          }
          if (sig.falters && view().getInt32(FAULT, true)) {
            view().setInt32(FAULT, 0, true);
            throw falter(WHY, sig.falters);
          }
          return outside(lift(result, sig.result), sig.result);
        });
      } catch (err) {
        if (sig.waits) return Promise.reject(err);
        throw err;
      } finally {
        if (depth === 0) collect();
      }
    };
    exports[name] = !sig.params.some(holdsArtifacts) ? call : async (...args) => {
      const read = await readFiles(args, sig.params);
      return withFiles(read, () => call(...args));
    };
  }
  wasm.$deadline(Infinity);
  heapStart = wasm["$.0"].value;
  heapLimit = minHeap && heapStart + minHeap;
  depth++;
  const main = wasm.$main(); // run the top-level statements
  depth--;
  if (types.main) await start(main, { result: "void" });
  else collect();
  return { exports, types, memory: wasm.memory, card, showOn };
}
