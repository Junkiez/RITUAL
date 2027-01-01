# Ritual and JavaScript

`build -o web/app.wasm` also writes `web/app.js`, an ES module with everything wired up, and `web/app.d.ts`
with its types. Importing the module loads the wasm file next to it, runs the top-level code and gives you the exports:

```js
import { fib, reverse } from "./app.js";
reverse("abc"); // "cba"
```

Functions that the program needs from JavaScript are bound in the source, and their result defaults to `void`:

```ts
summon ritual circle(x, y, radius, hue) from "./page.js"; // a named export of that module
summon ritual alert(message: words);                       // without "from": a global
```

In JavaScript, a `float[]` is a `Float32Array`, a `half[]` as well, an `int[]` an `Int32Array`, a `byte[]` a `Uint8Array`, a `tiny[]` an `Int8Array`, and a matrix `{ shape: [rows, columns], data }`, as is a `float4x4`. A `float3` is `[x, y, z]`. Your functions may
give plain arrays instead.

Big matrix multiplications use up to 8 cores by themselves, in workers that start while the module loads. A browser only allows that on pages that are "cross-origin isolated":
the server has to send `Cross-Origin-Opener-Policy: same-origin` and `Cross-Origin-Embedder-Policy: require-corp` or `credentialless`, as
`ritual serve` does. Everywhere else one core does the work.

They can also run on the [graphics card](graphics.md).

Module paths are used as written, so relative ones are relative to the generated file. It uses top-level `await`,
which all current browsers and Node support. `build` refuses to replace a `.js` or `.d.ts` file it did not generate.
