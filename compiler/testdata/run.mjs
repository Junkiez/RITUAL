// Runs a compiled module and prints its output: node run.mjs file.wasm [js expression using `x` = exports]
import { readFile } from "node:fs/promises";
import { load } from "../loader.js";
import { formats } from "../formats.js";
import { safetensors } from "../safetensors.js";

const [file, expr] = process.argv.slice(2);
try {
  const { exports, memory } = await load(await readFile(file), {
    formats: { ...formats, safetensors },
    minHeap: 0, // free memory at every opportunity, to find mistakes
    host: { twice: (s) => s + s, same: (x) => x, total: (a) => a.reduce((p, q) => p + q, 0), flag: (b) => !b,
      later: (s, ms) => new Promise((resolve) => setTimeout(resolve, ms, s)),
      refuse: async (why) => { throw new Error(why); },
      wild: async (why) => { throw why; },
      risky: (n) => { if (n > 2) throw new Error("too much"); return n; } },
  });
  if (expr) console.log(JSON.stringify(await new Function("x", "size", "return " + expr)(exports, () => memory.buffer.byteLength)));
} catch (err) {
  console.log(String(err));
}
