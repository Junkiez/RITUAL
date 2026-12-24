// The files for the generated modules in Node. "ritual run -files" brings its own.
import { readFileSync, writeFileSync } from "node:fs";

const place = (name) => new URL("./data/" + name, import.meta.url);

export const read = (name) => new Uint8Array(readFileSync(place(name)));
export const write = (name, bytes) => writeFileSync(place(name), bytes);
