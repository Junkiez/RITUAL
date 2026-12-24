// A worker that compiles. The compiler is a Ritual program; see self/compiler.rit.
import { compile, wrap } from "./compiler.js";

postMessage({ ready: true });

// With the name of a .wasm file, the answer also has the module for it and its typings.
onmessage = ({ data: { id, files, wasmFile } }) => {
  const start = performance.now();
  try {
    const { wasm, warnings } = compile(files, false, false);
    const wrapper = wasmFile && wrap(files, wasmFile);
    postMessage({ id, wasm, warnings, wrapper, ms: performance.now() - start });
  } catch (err) {
    postMessage({ id, mistake: err.reason ?? { line: 0, col: 0, path: "", text: String(err) } });
  }
};
