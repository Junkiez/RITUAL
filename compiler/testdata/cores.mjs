// Runs work(n) of a module on one core and on several, and checks that those
// really helped: node cores.mjs file.wasm n
import { readFile } from "node:fs/promises";
import { load } from "../loader.js";

const [file, n] = process.argv.slice(2);
const bytes = await readFile(file);
console.log("one", (await load(bytes, { cores: 1 })).exports.work(+n));
let used = 0;
const notify = Atomics.notify;
Atomics.notify = (...args) => { used++; return notify(...args); };
const many = (await load(bytes, { cores: 3 })).exports;
let result = many.work(+n);
for (let i = 0; i < 100 && !used; i++) { // until the workers have started
  await new Promise((resolve) => setTimeout(resolve, 50));
  result = many.work(+n);
}
console.log("many", result);
console.log("used", used > 0);
