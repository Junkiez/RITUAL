// Safetensors for the loader: the file format for the weights of neural networks.
// The compiler adds this to the generated module only if the program uses it.
// host/safetensors.go does exactly the same, with the same messages.
//
// A file starts with 8 bytes for the length of a header in JSON, which has the type,
// shape and place of each tensor by name. Then come the numbers. The name of a tensor
// is its path in the archetype, such as "layers.0.weight". Words go to the metadata.
export const safetensors = (() => {
  const SIZES = { __proto__: null, F64: 8, F32: 4, F16: 2, BF16: 2, I64: 8, I32: 4, I16: 2, I8: 1, U64: 8, U32: 4, U16: 2, U8: 1, BOOL: 1 };
  const KINDS = { number: "F64", float: "F32", half: "F16", int: "I32", byte: "U8", tiny: "I8", boolean: "BOOL" };
  // A float3 is a tensor with 3 numbers, a float3[] has a row for each, and a float4x4 is 4 by 4.
  const small = (t) => /^float(4x4|[234](\[\])?)$/.test(t);
  const base = (t) => (small(t) ? "float" : t.replace(/\[,*\]$/, ""));
  const isTensor = (t) => /^(number|float|half|int|byte|tiny)(\[,*\])?$/.test(t) || t === "boolean" || small(t);
  const rank = (t) => (small(t) ? (t.length > 6 ? 2 : 1) : t.endsWith("]") ? t.split(",").length : 0);
  const width = (t) => (small(t) ? Number(t[5]) : 0); // what the last size has to be, if not 0
  const product = (shape) => shape.reduce((a, b) => a * b, 1);

  function write(value, type, types, { toHalf }) {
    const tensors = [], words = [];
    const visit = (v, t, path, around) => {
      const inner = (name) => (path ? path + "." + name : name);
      if (small(t) && t.endsWith("]")) {
        tensors.push({ path, dtype: "F32", shape: [v.length, width(t)], data: v.flat() });
      } else if (isTensor(t)) {
        const data = rank(t) === 0 ? [Number(v)] : rank(t) === 1 ? v : v.data;
        tensors.push({ path, dtype: KINDS[base(t)], shape: rank(t) === 0 ? [] : rank(t) === 1 ? [v.length] : v.shape, data });
      } else if (t.endsWith("]")) {
        v.forEach((x, i) => visit(x, t.slice(0, -2), inner(String(i)), around));
      } else if (Object.hasOwn(types.archetypes, t)) {
        if (around.includes(v)) throw new TypeError("this archetype contains itself, so it cannot become safetensors");
        for (const [name, u] of types.archetypes[t]) visit(v[name], u, inner(name), [...around, v]);
      } else {
        words.push([path, v]);
      }
    };
    visit(value, type, "", []);
    // The largest numbers go first, so that all of them are aligned.
    tensors.sort((a, b) => SIZES[b.dtype] - SIZES[a.dtype]);
    let at = 0;
    const entries = words.length ? [`"__metadata__":{${words.map(([k, v]) => JSON.stringify(k) + ":" + JSON.stringify(v)).join(",")}}`] : [];
    for (const t of tensors) {
      const from = at;
      at += t.data.length * SIZES[t.dtype];
      entries.push(`${JSON.stringify(t.path)}:{"dtype":"${t.dtype}","shape":[${t.shape.join(",")}],"data_offsets":[${from},${at}]}`);
    }
    const header = new TextEncoder().encode(`{${entries.join(",")}}`);
    const length = Math.ceil(header.length / 8) * 8;
    const out = new Uint8Array(8 + length + at).fill(32, 8, 8 + length);
    const view = new DataView(out.buffer);
    view.setUint32(0, length, true);
    out.set(header, 8);
    let p = 8 + length;
    for (const { dtype, data } of tensors) {
      for (const x of data) {
        if (dtype === "F64") view.setFloat64(p, x, true);
        else if (dtype === "F32") view.setFloat32(p, x, true);
        else if (dtype === "F16") view.setUint16(p, toHalf(x), true);
        else if (dtype === "I32") view.setInt32(p, x, true);
        else view.setUint8(p, x);
        p += SIZES[dtype];
      }
    }
    return out;
  }

  const wrong = () => new Error("this is not safetensors");
  const isWhole = (x) => Number.isSafeInteger(x) && x >= 0;
  const isObject = (x) => x !== null && typeof x === "object" && !Array.isArray(x);

  function open(bytes) {
    const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.length);
    if (bytes.length < 8) throw wrong();
    const length = view.getUint32(0, true), start = 8 + length;
    if (view.getUint32(4, true) !== 0 || start > bytes.length) throw wrong();
    let header;
    try {
      header = JSON.parse(new TextDecoder("utf-8", { fatal: true, ignoreBOM: true }).decode(bytes.subarray(8, start)));
    } catch {
      throw wrong();
    }
    if (!isObject(header)) throw wrong();
    const tensors = new Map(), words = new Map();
    for (const [name, t] of Object.entries(header)) {
      if (name === "__metadata__") {
        if (!isObject(t)) throw wrong();
        for (const [k, v] of Object.entries(t)) {
          if (typeof v !== "string") throw wrong();
          words.set(k, v);
        }
        continue;
      }
      if (!isObject(t) || typeof t.dtype !== "string" || !Array.isArray(t.shape) || !t.shape.every(isWhole)
        || !Array.isArray(t.data_offsets) || t.data_offsets.length !== 2 || !t.data_offsets.every(isWhole)) throw wrong();
      const [from, to] = t.data_offsets;
      const size = SIZES[t.dtype];
      if (from > to || to > bytes.length - start || size && product(t.shape) * size !== to - from) throw wrong();
      tensors.set(name, { dtype: t.dtype, shape: t.shape, at: start + from });
    }
    return { view, tensors, words };
  }

  function parse(bytes, type, types, { fromHalf, packed }) {
    const { view, tensors, words } = open(bytes);
    const word = new DataView(new ArrayBuffer(4));
    const get = {
      F64: (p) => view.getFloat64(p, true), F32: (p) => view.getFloat32(p, true), F16: (p) => fromHalf(view.getUint16(p, true)),
      BF16: (p) => (word.setUint32(0, view.getUint16(p, true) << 16), word.getFloat32(0)),
      I64: (p) => Number(view.getBigInt64(p, true)), I32: (p) => view.getInt32(p, true), I16: (p) => view.getInt16(p, true), I8: (p) => view.getInt8(p),
      U64: (p) => Number(view.getBigUint64(p, true)), U32: (p) => view.getUint32(p, true), U16: (p) => view.getUint16(p, true), U8: (p) => view.getUint8(p),
      BOOL: (p) => (view.getUint8(p) ? 1 : 0),
    };
    const only = { int: ["I32", "I16", "U16", "I8", "U8", "BOOL"], byte: ["U8", "BOOL"], tiny: ["I8"], boolean: ["BOOL"] };
    const names = [...tensors.keys(), ...words.keys()];
    const visit = (t, path) => {
      const inner = (name) => (path ? path + "." + name : name);
      if (isTensor(t)) {
        const f = tensors.get(path);
        if (!f) throw new Error(`'${path}' is missing`);
        const elem = base(t);
        if (!(only[elem] ?? Object.keys(SIZES)).includes(f.dtype)) throw new Error(`'${path}' holds ${f.dtype}, which does not fit ${elem.replace("boolean", "thuth")}`);
        const wide = width(t);
        if (f.shape.length !== rank(t) && !(rank(t) === 0 && product(f.shape) === 1) || wide && f.shape.at(-1) !== wide || t === "float4x4" && f.shape[0] !== 4) {
          throw new Error(`'${path}' has the shape [${f.shape.join(", ")}], which does not fit ${t.replace("boolean", "thuth")}`);
        }
        const n = product(f.shape), size = SIZES[f.dtype], read = get[f.dtype];
        if (rank(t) === 0) return elem === "boolean" ? read(f.at) !== 0 : read(f.at);
        const data = elem === "number" ? new Array(n) : new (packed(small(t) ? "float[]" : t))(n);
        for (let i = 0; i < n; i++) data[i] = read(f.at + i * size);
        if (wide && t !== "float4x4") return rank(t) === 1 ? Array.from(data) : Array.from({ length: f.shape[0] }, (_, i) => Array.from(data.subarray(i * wide, (i + 1) * wide)));
        return rank(t) === 1 ? data : { shape: f.shape, data };
      }
      if (t.endsWith("]")) { // what is there, in order; there may be gaps
        const found = new Set(), start = path && path + ".";
        for (const name of names) {
          const [i] = name.startsWith(start) ? name.slice(start.length).split(".") : [""];
          if (/^(0|[1-9]\d{0,8})$/.test(i)) found.add(Number(i));
        }
        return [...found].sort((a, b) => a - b).map((i) => visit(t.slice(0, -2), inner(String(i))));
      }
      if (Object.hasOwn(types.archetypes, t)) return Object.fromEntries(types.archetypes[t].map(([name, u]) => [name, visit(u, inner(name))]));
      if (!words.has(path)) throw new Error(`'${path}' is missing`);
      const word = words.get(path);
      if (t !== "string" && !types.glyphs[t].includes(word)) throw new Error(`'${path}': expected one of the ${t} values (${types.glyphs[t].join(", ")})`);
      return word;
    };
    return visit(type, "");
  }

  return { write, parse, binary: true };
})();
