// A worker that runs one program. The page ends it if it takes too long for someone.
import { load } from "./loader.js";
import { formats } from "./formats.js";
import { safetensors } from "./safetensors.js";

let lines = [];
let last = 0;
let timer;
let picture, shown = 0; // the last picture, and when the page got one

function show() {
  if (picture) postMessage({ picture });
  picture = undefined;
  shown = performance.now();
}

function flush() {
  show();
  clearTimeout(timer);
  timer = undefined;
  if (lines.length > 0) postMessage({ lines });
  lines = [];
  last = performance.now();
}

onmessage = async ({ data: wasm }) => {
  const start = performance.now();
  try {
    await load(wasm, {
      formats: { ...formats, safetensors },
      behold(next) {
        picture = next;
        if (performance.now() - shown > 15) show();
        else timer ??= setTimeout(flush, 15);
      },
      log(line) {
        lines.push(line);
        if (performance.now() - last > 50) flush();
        else timer ??= setTimeout(flush, 50); // while the program waits
      },
    });
    flush();
    postMessage({ done: true, ms: performance.now() - start });
  } catch (err) {
    flush();
    postMessage({ done: true, error: String(err) });
  }
};
