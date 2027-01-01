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

  const isGlyph = (type) => Object.hasOwn(types.glyphs, type);

  const kindOf = new WeakMap(); // which archetype of a spirit something is; see compiler/spirits.go

  // "seen" holds the archetypes already copied in this call, by address. It keeps
  // one archetype one object, and ends cycles.
  function lift(value, type, seen = new Map()) {
    if (staleOnCard && !(isMovable(type) && currentList(value >>> 0, false))) look(type);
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
    if (isGlyph(type)) return types.glyphs[type][value];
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
  const isMovable = (type) => /^(number|float|half|int|byte|tiny|float[234])\[,*\]$/.test(type);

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
    if (!isGlyph(type)) return lowerArchetype(value, type, seen);
    const index = types.glyphs[type].indexOf(value);
    if (index < 0) throw new TypeError(`"${value}" is not one of the ${type} values (${types.glyphs[type].join(", ")})`);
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

  // lowerPicture makes a vision of whatever a canvas can draw.
  function lowerPicture(picture) {
    let from = picture;
    if (!(picture.data && picture.width)) {
      if (picture instanceof Blob) throw new TypeError("a picture has to be ready: await createImageBitmap(file)");
      const wide = picture.naturalWidth ?? picture.videoWidth ?? picture.displayWidth ?? picture.width;
      const high = picture.naturalHeight ?? picture.videoHeight ?? picture.displayHeight ?? picture.height;
      if (!(wide > 0 && high > 0) || !globalThis.OffscreenCanvas) throw new TypeError("expected a vision or a picture that has been loaded");
      const context = new OffscreenCanvas(wide, high).getContext("2d");
      context.drawImage(picture, 0, 0, wide, high);
      from = context.getImageData(0, 0, wide, high);
    }
    const { data, width, height } = from;
    const list = wasm.$alloc(12) >>> 0, at = wasm.$alloc(data.length * 4) >>> 0;
    new Uint32Array(wasm.memory.buffer, list, 3).set([data.length / 4, data.length / 4, at]);
    const to = new Float32Array(wasm.memory.buffer, at, data.length);
    for (let i = 0; i < to.length; i++) to[i] = data[i] / 255;
    const [first, second, third, size] = places("vision"), ptr = wasm.$alloc(size) >>> 0;
    write(ptr + first, width, "int");
    write(ptr + second, height, "int");
    write(ptr + third, list, "float4[]");
    return ptr;
  }

  function lowerArchetype(value, type, seen) {
    if (type === "vision" && value !== null && typeof value === "object" && !value.pixels) return lowerPicture(value);
    if (value === null || typeof value !== "object") throw new TypeError(`expected ${type === "artifact" ? "an artifact" : `a ${type} archetype`}, got ${value}`);
    if (!seen.has(type)) seen.set(type, new Map());
    const made = seen.get(type);
    if (made.has(value)) return made.get(value);
    const fields = types.archetypes[type], at = places(type);
    const tag = (types.kinds?.indexOf(type) ?? -1) + 1; // for a spirit, which has to know what it is
    const ptr = (wasm.$alloc(at.at(-1) + (tag && 8)) >>> 0) + (tag && 8);
    if (tag) view().setUint32(ptr - 8, tag, true);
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
    if (typeof value === "string" && isGlyph(type)) {
      if (types.glyphs[type].includes(value)) return value;
      throw new Error(`${where}expected one of the ${type} values (${types.glyphs[type].join(", ")})`);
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
    movedOnCard(heapStart, 0); // lists are about to move; nothing is on its way to the card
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
        cardMoves?.set(old[at + 2], out[to + 2]);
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
    if (cardMoves) movedOnCard(heapStart, 1); // what is on the card has new addresses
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
      try {
        return fn();
      } finally {
        catchUp(); // an error in there was before whatever came after it
        if (depth === 1) {
          needed();
          forgive();
        }
      }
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
    if (now - since < 10 || depth >= 50 || redoing || !(timers[0]?.due <= now)) return now;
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
    gpu: (id, how) => (types.chants && card.on ? how === 2 ? payUp(id) : chant(id, how) : 0),
    settle: (reads, writes) => fetchCard(reads, writes),
    look: (list, how) => { how & 4 ? unneededList(list >>> 0) : currentList(list >>> 0, how & 2); },
    moved: (from, to) => movedOnCard(from >>> 0, to >>> 0),
    work: (id, step) => (card.on || step === 2 ? work(id, step) : 0),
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
          worker.onerror = () => done({ why: "the worker for it could not start" });
        }).then(({ why, bad }) => { card.on = !(card.why = why); card.bad = new Set(bad); });
        worker.postMessage({ memory, shader: part && webgpu.shader, library: webgpu.chant, chants: types.chants ?? [], workLibrary: webgpu.work, works: types.works ?? [], shown });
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
    const send = (which) => {
      Atomics.store(state, 12, 0);
      Atomics.store(state, 13, which);
      Atomics.add(state, 11, 1);
      Atomics.notify(state, 11);
    };
    const onCard = (which = 0) => {
      send(which);
      return answer(which);
    };
    const answer = (which) => {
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
    shared = { memory, state, onCard, send, answer, base: 64 + cores * 128 };
    if (!part) return alone;
    return (a, p, c, rows, k, cols) => {
      const isTeam = Atomics.load(state, 3) >= cores - 1;
      const mayUseCard = card.on && !works.refused;
      if (!isTeam && !mayUseCard) return 0;
      flushWorks();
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
      if (mayUseCard && Math.max(...sizes) * 1.25 <= Atomics.load(state, 14)) [way, tried] = choose(rows * k * cols);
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
  // How long the fastest one took as long as the program waited, and the last one, if it was
  // timed on the card. Later, the program only waits if something needs the result before the
  // next chant. Without that, there is no trip to the card and back.
  let trip = Infinity, lastChant, trial;
  const cardTime = (t, later) => (later && !t.needed ? Math.max(Math.min(...t.card) - trip, 0) : Math.min(...t.card));
  // together returns whether the card is faster if it does all chants that may have to do with
  // the same lists. If the processor does one in between, everything has to come back, and
  // nobody sees that in the time of a single one.
  function together(id) {
    const uses = (i) => types.chants[i].lists.reduce((all, l) => all | l.uses, 0);
    if (!chants[id].group) {
      const group = chants[id].group = new Set([id]); // this finds what is added on the way, too
      for (const i of group) types.chants.forEach((_, j) => { if (uses(i) & uses(j)) group.add(j); });
    }
    let cpu = 0, onCard = 0;
    for (const i of chants[id].group) {
      const st = chants[i], t = st?.last;
      if (!t) continue;
      if (t.cpu.length < 2 || t.card.length < 2) return false;
      if (Math.min(...t.card) === Infinity) continue;
      cpu += st.calls * Math.min(...t.cpu);
      onCard += st.calls * cardTime(t, types.chants[i].saved && !st.wary);
    }
    return onCard < cpu;
  }
  function needed() {
    if (lastChant) lastChant.needed = true;
    lastChant = undefined;
  }
  const lanesOf = (kind) => (kind === "m" ? 16 : +kind || 1);

  // With done, the program did the chant.
  function chant(id, done) {
    const st = chants[id] ??= { times: new Map(), faults: 0, calls: 0 };
    if (done && types.chants[id].tape) { // nobody needs the way back
      dropOlds(types.chants[id]);
      return 1;
    }
    if (done) {
      // It made the card copy things back, which will have to go there again.
      if (st.tried?.cpu.length < 2) st.tried.cpu.push(performance.now() - st.start + copied - st.copied);
      st.tried = undefined;
      return 0;
    }
    if (st.faults >= 3) return 0;
    const info = types.chants[id];
    const count = view().getInt32(info.at + 4, true);
    if (info.tape) { // the way back of a gradient; the card has already done the way there
      lastChant = undefined;
      return chantOnCard(info, id, st, count, false) || loseCard();
    }
    if (count <= 0) return 0;
    if (gpu === "on") return chantOnCard(info, id, st, count, true);
    if (info.along) { // the card did the chant before, so its time also has this one
      const start = performance.now();
      lastChant = undefined;
      const ok = chantOnCard(info, id, st, count, !trial);
      if (trial) trial.card[trial.card.length - 1] += performance.now() - start;
      return ok;
    }
    trial = undefined;
    // For about as many rounds, "auto" tries both twice and then takes the faster one.
    const key = Math.round(Math.log2(count) * 2);
    if (!st.times.has(key)) st.times.set(key, { card: [], cpu: [] });
    const t = st.times.get(key);
    const unsure = t.card.length < 2 || t.cpu.length < 2;
    st.last = t;
    st.calls++;
    // The card goes first, because it only gets the lists once.
    if (unsure ? t.card.length >= 2 : Math.min(...t.cpu) <= cardTime(t, info.saved && !st.wary) && (Math.min(...t.card) === Infinity || !together(id))) {
      lastChant = undefined;
      st.tried = t;
      st.start = performance.now();
      st.copied = copied;
      return 0;
    }
    const start = performance.now();
    const ok = chantOnCard(info, id, st, count, !unsure);
    lastChant = undefined;
    if (!ok) [t.card, t.needed] = [[Infinity, Infinity], true];
    else if (t.card.length < 2) {
      const took = performance.now() - start;
      t.card.push(took);
      t.needed = false;
      trip = Math.min(trip, took);
      lastChant = trial = t;
    }
    return ok;
  }

  // With sure, the program knows already how long the card takes. The result is 0 if the program
  // has to do the chant. If it is more than 1, the totals are still on the card; see payUp.
  function chantOnCard(info, id, st, count, sure) {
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
      const old = l.old ? olds.get(word(info.at + 4 * l.old)) : undefined;
      if (l.old && !old) return 0;
      const n = old ? old.n : word(at), data = word(at + 8);
      inputs[l.word] = n;
      if (l.rank > 1) for (let d = 0; d < l.rank; d++) inputs[l.word + 1 + d] = word(at + 12 + 4 * d);
      const same = (o) => o.at === data && o.n === n && o.kind === l.kind;
      lists.push(old ?? cardLists.find(same) ?? lists.find(same) ?? newCardList(l, data, n, word));
    }
    if (!areApart(info.lists, lists)) return 0;
    for (const w of info.alone ?? []) {
      if (lists.some((l) => !l.kind && l.places.includes(inputs[w]))) return 0;
    }
    // Once it has worked, the program goes on while the card is at it.
    const later = sure && info.saved && st.good >= 2 && !st.wary && lists.every((l) => l.n);
    if (sent.length && (!later || isInTheWay(info, lists))) {
      const before = undone;
      catchUp();
      if (before !== undone) return chantOnCard(info, id, st, count, sure); // the lists are other ones now
    }
    makeRoom(lists);
    flushWorks();
    const fresh = lists.filter((l, i) => !l.held && lists.indexOf(l) === i);
    const back = info.back && types.chants[info.back];
    if (back && !keepOlds(back, lists, word)) return 0;
    giveSlots(fresh);

    // What the worker gets: rounds, inputs, totals and their size, how many lists there are on
    // the card, whether nobody waits for the result, and which lists. For each list of the chant:
    // which it is, how large, where it is or 0 if the card has it, and whether it changes.
    const totals = info.totals ?? [];
    const width = totals.reduce((sum, kind) => sum + lanesOf(kind), 0);
    const debt = later && width ? ++debts + 1 : 0;
    const slots = slotsInUse();
    const job = [count, 0, 0, count * width * 4, slots.length, later ? 1 : 0, debt, forgiven, ...slots];
    let end = base + 4 * (job.length + 4 * lists.length);
    const room = (size) => {
      const at = Math.ceil(end / 16) * 16;
      end = at + size;
      return at;
    };
    job[1] = room(info.words * 4);
    if (!later) job[2] = room(job[3]);
    for (const l of fresh) l.to = room(l.size) >> 2;
    lists.forEach((l, i) => job.push(l.slot, l.size, l.held ? 0 : l.to * 4, info.lists[i].write ? 1 : 0));
    const missing = Math.ceil((end - memory.buffer.byteLength) / 65536);
    try {
      if (missing > 0) memory.grow(missing);
    } catch {
      if (back) dropOlds(back);
      return 0;
    }
    const theirs = {
      f: new Float32Array(memory.buffer), i: new Int32Array(memory.buffer), u: new Uint32Array(memory.buffer),
    };
    theirs.u.set(job, base >> 2);
    theirs.u.set(inputs, job[1] >> 2);
    const mine = arraysOf(buffer);
    for (const l of fresh) toCard(l, mine, theirs);
    const one = later && {
      id, lists, size: job[3], before: lists.map((l) => ({ fresh: !l.held, stale: l.stale, changed: [...l.changed] })),
      save: mine.bytes.slice(info.save, info.save + info.saved),
      copies: lists.reduce((sum, l, i) => sum + (info.lists[i].write ? l.size : 0), 0),
    };
    state[4] = base;
    if (!onCard(id + 1)) {
      if (back) dropOlds(back);
      if (++st.faults === 3 && !info.tape) {
        console.warn("ritual: a chant with @gpu now always runs on the processor: the graphics card could not do it, or it does something that only the processor can deal with, such as an index beyond the end or a whole number over 2 billion");
      }
      return 0;
    }
    st.good = (st.good ?? -1) + 1;
    if (later) sent.push(one);
    if (debt) owed.set(debt, one);
    for (const l of fresh) l.held = true;
    cardLists.push(...fresh.filter((l) => !info.lists[lists.indexOf(l)].old));
    if (info.tape) dropOlds(info);
    lists.forEach((l, i) => {
      const { write, writes = 0, fields = [], old } = info.lists[i];
      if (!write || old) return;
      l.stale |= writes;
      fields.forEach(([, , changes], j) => { l.changed[j] ||= changes; });
      cardLists = cardLists.filter((m) => m === l || !overlap(l, m));
    });
    cardLists = cardLists.filter((l) => l.n); // the address of an empty one says nothing
    markCard();
    if (!later) addUp(info, job[2], job[3]);
    return debt || 1;
  }

  // addUp puts the sums of what the rounds add where the program expects them.
  function addUp({ totals = [], at }, start, size) {
    const theirs = arraysOf(shared.memory.buffer), mine = arraysOf(wasm.memory.buffer);
    const width = totals.reduce((sum, kind) => sum + lanesOf(kind), 0);
    let first = start >> 2;
    const last = first + size / 4;
    totals.forEach((kind, i) => {
      const to = at - 16 * (totals.length - i);
      const from = kind === "i" ? theirs.i : theirs.f;
      for (let lane = 0; lane < lanesOf(kind); lane++) {
        let sum = 0;
        for (let at = first + lane; at < last; at += width) sum += from[at];
        if (kind === "i" || kind === "f") mine.d[to >> 3] = sum;
        else mine.f[(to >> 2) + lane] = sum;
      }
      first += lanesOf(kind);
    });
  }

  // ---- Lists as they were before a chant ----
  //
  // The way back of a gradient needs what the rounds have read. If that may change, there is a
  // copy from before the chant, if possible on the card. The same is in host/olds.go.

  const olds = new Map(); // by the number that the program gets
  let lastOld = 0;
  const slotsInUse = () => [...cardLists, ...olds.values()].filter((l) => l.held).map((l) => l.slot);

  // keepOlds makes the copies for the chant back, before the one there starts, which has the lists.
  function keepOlds(back, lists, word) {
    for (const info of back.lists) {
      if (!info.old || !word(back.at + 4 * info.old)) continue;
      const at = word(back.at + 4 * info.word), n = word(at), data = word(at + 8);
      const same = (o) => o.at === data && o.n === n && o.kind === info.kind;
      const from = lists.find(same) ?? cardLists.find(same) ?? newCardList(info, data, n, word);
      const { kind, fields, size } = from;
      const old = { kind, fields, n, size, at: 0, low: 0, up: 0, stale: 0, changed: fields.map(() => false) };
      const all = [...olds.values()].reduce((sum, l) => sum + l.size, size);
      if (all > 2 ** 29) {
        dropOlds(back);
        return false;
      }
      if (from.held) {
        const lists = new Set(slotsInUse());
        for (old.slot = 0; lists.has(old.slot);) old.slot++;
        new Uint32Array(shared.memory.buffer).set([from.slot, old.slot, size], shared.base >> 2);
        shared.state[4] = shared.base;
        if (!shared.onCard(-6)) {
          dropOlds(back);
          return false;
        }
        old.held = true;
      } else {
        const bytes = new ArrayBuffer(Math.ceil(size / 8) * 8);
        from.to = 0;
        toCard(from, arraysOf(wasm.memory.buffer), arraysOf(bytes));
        old.data = new Uint32Array(bytes, 0, size / 4);
      }
      olds.set(++lastOld, old);
      view().setUint32(back.at + 4 * info.old, lastOld, true);
    }
    return true;
  }

  function dropOlds({ at, lists }) {
    for (const { old } of lists) if (old) olds.delete(view().getUint32(at + 4 * old, true));
  }

  // ---- Chants that the program does not wait for ----
  //
  // The worker only sends these to the card, and the program goes on. Before it sees a result,
  // or changes a list that such a chant needs, or anything in the memory moves, and when a call
  // ends, it catches up. If one was too much for the card, what this one and those after it did
  // is taken back, and the program does them, with what it has saved for that; see
  // compiler/redo.go. The same is in host/sent.go.

  let sent = []; // { id, lists, how these were before, the memory with what the program saved, bytes of copies }
  let undone = 0; // how often some were taken back
  let redoing = false;
  const isSent = (l) => sent.some((s) => s.lists.includes(l));

  // Totals that the program will ask for, by a number above 1; see compiler/owed.go.
  const owed = new Map();
  let debts = 0, forgiven = 1; // nobody asks for those up to this one

  function payUp(debt) {
    const one = owed.get(debt);
    if (!one) throw new Error("nobody owes these totals");
    if (sent.includes(one)) {
      needed();
      catchUp();
    }
    owed.delete(debt);
    const info = types.chants[one.id];
    if (one.totals) {
      new Uint8Array(wasm.memory.buffer).set(one.totals, info.at - one.totals.length);
      return 1;
    }
    const start = performance.now();
    addUp(info, readCard(-5, debt, one.size), one.size);
    copied += performance.now() - start;
    return 1;
  }

  function forgive() {
    owed.clear();
    olds.clear();
    forgiven = debts + 1;
  }

  // readCard brings something from the card into the memory that is shared, and says where.
  function readCard(what, which, size) {
    const { memory, state, onCard, base } = shared;
    const at = Math.ceil((base + 12) / 16) * 16;
    const missing = Math.ceil((at + size - memory.buffer.byteLength) / 65536);
    if (missing > 0) memory.grow(missing);
    new Uint32Array(memory.buffer).set([which, size, at], base >> 2);
    state[4] = base;
    if (!onCard(what)) loseCard();
    return at;
  }

  // isInTheWay returns whether a chant with these lists would need others to come back or go.
  function isInTheWay(info, lists) {
    if (lists.some((l, i) => cardLists.some((m) => m !== l && (!l.held && m.stale || info.lists[i].write) && overlap(l, m)))) return true;
    const size = [...lists.filter((l) => !l.held), ...cardLists].reduce((sum, l) => sum + l.size, 0);
    return size > 2 ** 29 || sent.length >= 64 || sent.reduce((sum, s) => sum + s.copies, 0) > 2 ** 28;
  }

  function catchUp() {
    if (!sent.length) return;
    const all = sent;
    sent = [];
    flushWorks();
    const { memory, state, onCard, base } = shared;
    new Uint32Array(memory.buffer)[base >> 2] = all.length;
    state[4] = base;
    if (!onCard(-4)) loseCard();
    const good = new Uint32Array(memory.buffer)[base >> 2];
    if (good === all.length) return;

    undone++;
    chants[all[good].id].wary = true; // the program always waits for this one now
    for (const s of all.slice(good).reverse()) {
      s.lists.forEach((l, i) => {
        const { fresh, stale, changed } = s.before[i];
        [l.stale, l.changed] = [stale, changed];
        if (!fresh) return;
        l.held = false;
        cardLists = cardLists.filter((m) => m !== l);
      });
    }
    for (const l of cardLists) copyBack(l);
    cardLists = [];
    markCard();
    redoing = true;
    try {
      for (const one of all.slice(good)) {
        const { id, save } = one, { at, totals = [] } = types.chants[id];
        const block = () => new Uint8Array(wasm.memory.buffer, types.chants[id].save, save.length);
        const now = block().slice(); // the program may be about to start this chant again
        block().set(save);
        wasm[`$redo${id}`](0);
        try {
          wasm[`$redo${id}`](1);
          one.totals = new Uint8Array(wasm.memory.buffer).slice(at - 16 * totals.length, at);
        } finally {
          wasm[`$redo${id}`](2);
          block().set(now);
        }
      }
    } finally {
      redoing = false;
    }
  }

  function giveSlots(lists) {
    const slots = new Set(slotsInUse());
    let slot = 0;
    for (const l of lists) {
      while (slots.has(slot)) slot++;
      slots.add(l.slot = slot);
    }
  }

  // ---- Operations on whole matrices on the graphics card ----
  //
  // The program puts what the shader needs into its memory and asks; see compiler/works.go.
  // Nobody waits for the card here: the result is a list that is newer there. Operations are
  // collected, and the worker gets many at once. The same is in host/works.go.

  const works = {
    classes: new Map(), // what is faster, by about how many steps
    open: [], spent: 0, // since the program has waited for the last time
    tried: null, start: 0, refused: false, // while the processor does one
    liked: false, // whether the last large multiplication went to the card
    batch: [], steps: 0, end: 0, // for the worker
    sent: false, // it has not said yet that it took the last batch
  };

  function classOf(steps) {
    const key = Math.round(2 * Math.log2(steps));
    if (!works.classes.has(key)) works.classes.set(key, { waits: 0, card: [], cpu: [] });
    return works.classes.get(key);
  }

  // waited shares the time among all that was sent.
  function waited(took) {
    const total = works.open.reduce((sum, o) => sum + o.steps, 0);
    const seen = new Set([undefined]);
    for (const { of, steps } of works.open) {
      if (seen.has(of)) continue;
      seen.add(of);
      if (++of.waits > 1 && of.card.length < 4) of.card.push((took + works.spent) * steps / total);
    }
    works.open = [];
    works.spent = 0;
  }

  // With 0, work says whether the card should do an operation. With 1, it sends it; the bits
  // after that say which operands nobody needs anymore. With 2, the processor has done one.
  function work(id, step) {
    const least = 2 ** 18, waits = 4; // the first one is for getting started
    if (step === 2) {
      works.tried?.cpu.push(performance.now() - works.start);
      works.tried = null;
      works.refused = false;
      return 0;
    }
    team ??= makeTeam();
    if (!shared || !card.on || card.bad?.has(id)) return 0;
    const info = types.works[id];
    const mem = view();
    const word = (at) => mem.getUint32(at, true);
    if (step === 0) {
      let newer = false;
      for (let i = 0; i < info.lists + (info.changes ?? 0); i++) {
        const at = word(info.at + 12 + 4 * i);
        if (!at) continue;
        if (!word(at)) return 0;
        const l = listAt(word(at + 8));
        newer ||= l?.stale;

      }
      if (!info.big) return newer || works.liked && word(word(info.at + 12)) >= least ? 1 : 0;
      const steps = word(info.at + 4) * word(info.at + 8);
      works.liked ||= gpu === "on";
      if (gpu === "on") return 1;
      if (steps < least) return newer ? 1 : 0;
      const c = classOf(steps);
      works.liked = true;
      if (c.waits < waits) return 1;
      if (c.cpu.length < 2) {
        works.tried = c;
        works.start = performance.now();
      } else if (Math.min(...c.card) < Math.min(...c.cpu)) return 1;
      works.refused = true;
      works.liked = false;
      return 0;
    }

    catchUp();
    const start = performance.now();
    const given = new Uint32Array(wasm.memory.buffer, info.at, 32).slice();
    given[0] = 0;
    const lists = [], { changes = 0 } = info;
    for (let i = 0; i < info.lists + (changes || 1); i++) {
      const at = given[3 + i], n = word(at), data = word(at + 8);
      if (!n) return 0;
      const same = (o) => o.kind === "f" && o.at === data && o.n === n;
      const known = (i < info.lists || changes) && (cardLists.find(same) ?? lists.find(same));
      if (known && i >= info.lists && lists.includes(known)) return 0; // a shader cannot have it twice
      lists.push(known || newCardList({ kind: "f", uses: info.uses }, data, n, word));
    }
    if (Math.max(...lists.map((l) => l.size)) + 16 > Atomics.load(shared.state, 14)) return 0;
    const result = changes ? undefined : lists[info.lists];
    if (result) cardLists = cardLists.filter((m) => lists.includes(m) || !overlap(result, m)); // nobody needs what was there
    makeRoom(lists);
    const fresh = lists.filter((l, i) => !l.held && lists.indexOf(l) === i);
    const upload = fresh.filter((l) => l !== result).reduce((sum, l) => sum + l.size + 16, 0);
    if (works.sent || works.batch.length >= 64 || works.end + upload > 2 ** 28) flushWorks();
    if (!card.on) return 0;
    if (!works.batch.length) works.end = Math.ceil(shared.base / 16) * 16;
    if (!roomFor(works.end + upload)) return 0;
    giveSlots(fresh);
    const job = [id, ...given];
    const sent = upload && { f: new Float32Array(shared.memory.buffer) };
    const mine = upload && { f: new Float32Array(wasm.memory.buffer) };
    for (const l of lists) {
      job.push(l.slot, l.size, 0);
      if (l.held || l === result) continue;
      l.to = works.end >> 2;
      job[job.length - 1] = works.end;
      sent.f.set(mine.f.subarray(l.at >> 2, (l.at >> 2) + l.n), l.to);
      works.end = Math.ceil((works.end + l.size) / 16) * 16;
      l.held = true;
      cardLists.push(l);
    }
    if (result) {
      result.held = true;
      cardLists.push(result);
    }
    for (const l of lists.slice(info.lists)) l.stale = info.uses;
    for (let i = 0; i < info.lists; i++) {
      if (step >> (2 + i) & 1 && lists.indexOf(lists[i]) === lists.lastIndexOf(lists[i])) cardLists = cardLists.filter((l) => l !== lists[i]);
    }
    markCard();
    works.batch.push(job);
    card.jobs++;
    const steps = given[1] * given[2];
    const open = { steps };
    if (info.big && steps >= least) open.of = classOf(steps);
    works.open.push(open);
    if ((works.steps += steps) > 2 ** 27) sendWorks();
    works.spent += performance.now() - start;
    return 1;
  }

  function roomFor(end) {
    const missing = Math.ceil((end - shared.memory.buffer.byteLength) / 65536);
    try {
      if (missing > 0) shared.memory.grow(missing);
    } catch {
      return false;
    }
    return true;
  }

  // sendWorks gives the worker what was collected, and does not wait for it.
  function sendWorks() {
    const slots = slotsInUse();
    const words = [works.batch.length, slots.length, ...slots, ...works.batch.flat()];
    works.batch = [];
    works.steps = 0;
    if (!roomFor(works.end + 4 * words.length)) return loseCard();
    new Uint32Array(shared.memory.buffer).set(words, works.end >> 2);
    shared.state[4] = works.end;
    shared.send(-3);
    works.sent = true;
  }

  // flushWorks is for whoever needs the worker, or the memory that it shares.
  function flushWorks() {
    if (works.sent) takenWorks();
    if (!works.batch.length) return;
    sendWorks();
    takenWorks();
  }

  function takenWorks() {
    works.sent = false;
    if (!shared.answer(-3)) loseCard();
  }

  function loseCard() {
    cardLost = true;
    throw new Error("the graphics card failed, and some results were only there");
  }

  const listAt = (data) => cardLists.find((l) => l.kind && l.at === data);

  // currentList makes sure that the program can read a list, or also change it.
  function currentList(list, change) {
    const l = list && listAt(view().getUint32(list + 8, true));
    if (l && (l.stale || change)) {
      if (cardLost) loseCard();
      if (isSent(l)) {
        const before = undone;
        catchUp();
        if (before !== undone) return true; // everything is back
      }
      copyBack(l);
      if (change) cardLists = cardLists.filter((m) => m !== l);
      markCard();
    }
    return true;
  }

  // unneededList forgets what the card has of a list that nobody reads anymore.
  function unneededList(list) {
    const l = list && listAt(view().getUint32(list + 8, true));
    if (!l) return;
    if (isSent(l)) catchUp();
    cardLists = cardLists.filter((m) => m !== l);
    markCard();
  }

  // movedOnCard follows a sweep; see movedOnCard in compiler/regions.go.
  let cardMoves, cardFloor = 0;
  function movedOnCard(from, to) {
    if (to > 1) return void cardMoves.set(from, to);
    if (!to) catchUp();
    if (!cardLists.length && !to) {
      cardMoves = undefined;
      return;
    }
    if (!to) { // everything from there on moves or goes
      cardFloor = from;
      cardMoves = new Map();
      const goes = (l) => l.n && (l.kind ? l.kind === "m" && l.at >= from : l.at >= from || l.up > from);
      for (const l of cardLists) if (goes(l)) copyBack(l);
      cardLists = cardLists.filter((l) => !goes(l));
    } else if (cardMoves) {
      cardLists = cardLists.filter((l) => {
        if (!l.kind || l.at < cardFloor) return true;
        const at = cardMoves.get(l.at);
        if (at === undefined) return false;
        [l.low, l.up, l.at] = [at, l.up - l.low + at, at];
        return true;
      });
      cardMoves = undefined;
    }
    markCard();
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
      if (!l.kind && write && !infos[i].old && !(l.single ||= new Set(l.places).size === l.n)) return false;
      return lists.slice(0, i).every((m, j) => infos[i].old || infos[j].old || !(write || infos[j].write) || !l.n || l !== m && !overlap(l, m));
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
    needed();
    const start = performance.now();
    flushWorks();
    l.to = readCard(-1, l.slot, l.size) >> 2;
    fromCard(l, arraysOf(wasm.memory.buffer), arraysOf(shared.memory.buffer));
    l.stale = 0;
    l.changed.fill(false);
    copied += performance.now() - start;
    waited(performance.now() - start);
  }

  // fetchCard makes sure that the program can read some kinds, and change others.
  function fetchCard(reads, writes) {
    if (cardLost) throw new Error("the graphics card failed, and some results were only there");
    if (cardLists.some((l) => l.stale & reads || l.uses & writes && isSent(l))) catchUp();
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
    if (l && isSent(l)) {
      const before = undone;
      catchUp();
      if (before !== undone) return showList(list, wide);
    }
    if (l) {
      needed();
      flushWorks();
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
    if (type === "float4x4") return bit("float4x4");
    if (type.endsWith("]")) {
      const of = type.slice(0, type.lastIndexOf("["));
      return bit("[]" + of) | kindsIn(of, seen);
    }
    if (!Object.hasOwn(types.archetypes, type)) return 0;
    return types.archetypes[type].reduce((all, [name, t]) => all | bit(type + "." + name) | kindsIn(t, seen), 0);
  }

  function toCard(l, mine, sent) {
    let to = l.to;
    if (l.data) return sent.u.set(l.data, to);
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
  catchUp();
  depth--;
  if (types.main) await start(main, { result: "void" });
  else collect();
  return { exports, types, memory: wasm.memory, card, showOn };
}
