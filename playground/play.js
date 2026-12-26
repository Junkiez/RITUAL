import { color } from "./colors.js";
import { zip } from "./zip.js";

const $ = (id) => document.getElementById(id);
const [code, paint, lines, out, status, example] = ["code", "paint", "lines", "out", "status", "example"].map($);

// ---- Compiling ----

const compiler = new Worker("compile.js", { type: "module" });
const waiting = new Map();
let count = 0;
let loaded;
const ready = new Promise((resolve) => (loaded = resolve));

async function compile(files, wasmFile) {
  await ready;
  const id = ++count;
  compiler.postMessage({ id, files, wasmFile });
  return new Promise((resolve) => waiting.set(id, resolve));
}

compiler.onmessage = ({ data }) => {
  if (data.ready) return loaded();
  waiting.get(data.id)(data);
  waiting.delete(data.id);
};
compiler.onerror = () => say("The compiler did not load. Make its files with: go run ./playground/build", true);

// The files of the program, of which the first one is the main one. A mistake is in the
// file with its path.
let files = [{ path: "main.rit", text: "" }];
let open = files[0];
let mistake = null;

function say(text, bad = false) {
  status.textContent = text;
  status.classList.toggle("bad", bad);
}

const amount = (ms) => (ms < 10 ? ms.toFixed(1) : Math.round(ms)) + " ms";

// Compiles the program, and says how that went.
let version = 0;
async function check() {
  const now = version;
  const res = await compile(files);
  if (now !== version) return null; // there is something newer
  mistake = res.mistake ?? null;
  const where = mistake && files.length > 1 ? mistake.path + ":" : "";
  if (mistake) say((mistake.line ? `${where}${mistake.line}:${mistake.col}: ` : "") + mistake.text, true);
  else say([`Compiled to ${res.wasm.length.toLocaleString("en")} bytes in ${amount(res.ms)}`, ...res.warnings.map((w) => `warning: ${w}`)].join("\n"));
  show();
  tabs();
  return mistake ? null : res.wasm;
}

// ---- Running ----

const keep = 2000; // lines of output
let program = null;

function print(text, kind = "") {
  const atEnd = out.scrollTop + out.clientHeight > out.scrollHeight - 30;
  const line = document.createElement("div");
  line.className = kind;
  line.textContent = text || " ";
  out.append(line);
  while (out.childElementCount > keep) out.firstChild.remove();
  if (atEnd) out.scrollTop = out.scrollHeight;
}

function stop() {
  program?.terminate();
  program = null;
  $("stop").disabled = true;
}

// Shows what the program beholds.
function showPicture(picture) {
  const canvas = $("picture");
  [canvas.hidden, canvas.width, canvas.height] = [false, picture.width, picture.height];
  canvas.getContext("2d").putImageData(picture, 0, 0);
}

function clearOutput() {
  out.replaceChildren();
  $("picture").hidden = true;
}

async function run() {
  stop();
  clearOutput();
  const wasm = await check();
  if (!wasm) return;
  stop(); // another one may have started meanwhile
  const worker = program = new Worker("run.js", { type: "module" });
  $("stop").disabled = false;
  worker.onmessage = ({ data }) => {
    if (worker !== program) return;
    if (data.picture) showPicture(data.picture);
    data.lines?.slice(-keep).forEach((line) => print(line));
    if (!data.done) return;
    if (data.error) print(data.error, "bad");
    else print(`Done in ${amount(data.ms)}`, "note");
    stop();
  };
  worker.postMessage(wasm);
}

// ---- Exporting ----

// Puts the texts of files into a module, where the compiler left lines such as "//$ loader.js".
async function complete(module) {
  const names = [...module.matchAll(/^\/\/\$ (.+)$/gm)].map((m) => m[1]);
  const texts = await Promise.all(names.map(async (name) => {
    const res = await fetch(name);
    if (!res.ok) throw new Error(`${name} is missing`);
    return (await res.text()).replaceAll("\r\n", "\n").replace(/^export (?=async function load|const)/m, "");
  }));
  let i = 0;
  return module.replace(/^\/\/\$ .+\n/gm, () => texts[i++]);
}

function download(blob, name) {
  const link = document.createElement("a");
  link.href = URL.createObjectURL(blob);
  link.download = name;
  link.click();
  setTimeout(() => URL.revokeObjectURL(link.href), 60000);
}

// Saves the program: the binary alone, or what "ritual build" writes as a zip.
async function save(kind) {
  const name = files[0].path.replace(/\.rit$/, "");
  if (!(await check())) return;
  try {
    const { wasm, wrapper, mistake } = await compile(files, name + ".wasm");
    if (mistake) return; // changed meanwhile; the next check tells
    if (kind === "wasm") return download(new Blob([wasm], { type: "application/wasm" }), name + ".wasm");
    download(zip([{ name: name + ".wasm", data: wasm }, { name: name + ".js", data: await complete(wrapper.js) }, { name: name + ".d.ts", data: wrapper.types }]), name + ".zip");
    const needs = new Set([...wrapper.js.matchAll(/^import .* from "(\.[^"]*)";$/gm)].map((m) => m[1]));
    if (needs.size > 0) say(`Exported ${name}.zip. ${name}.js also needs your own ${[...needs].join(", ")}`);
  } catch (err) {
    say(`Not exported: ${err.message ?? err}`, true);
  }
}

$("export").addEventListener("click", (e) => {
  const kind = e.target.closest("[data-kind]")?.dataset.kind;
  if (!kind) return;
  $("export").open = false;
  save(kind);
});
document.addEventListener("click", (e) => { if (!$("export").contains(e.target)) $("export").open = false; });
$("export").addEventListener("keydown", (e) => {
  if (e.key !== "Escape") return;
  $("export").open = false;
  $("export").querySelector("summary").focus();
});

// The compiler compiles its own source, which has to give the very file that is running.
async function compileItself() {
  $("self").disabled = true;
  stop();
  clearOutput();
  try {
    const [files, own] = await Promise.all([
      fetch("sources.json").then((r) => r.json()),
      fetch("compiler.wasm").then((r) => r.arrayBuffer()),
    ]);
    const lines = files.reduce((n, f) => n + f.text.split("\n").length, 0);
    print(`Compiling ${files.length} files with ${lines.toLocaleString("en")} lines…`, "note");
    const res = await compile(files);
    if (res.mistake) return print(`${res.mistake.path}:${res.mistake.line}:${res.mistake.col}: ${res.mistake.text}`, "bad");
    const now = new Uint8Array(own);
    const same = now.length === res.wasm.length && now.every((b, i) => b === res.wasm[i]);
    print(`${res.wasm.length.toLocaleString("en")} bytes in ${amount(res.ms)}`);
    if (same) print("The same bytes as the compiler that made them.");
    else print("Not the same bytes as the compiler that made them.", "bad");
  } catch (err) {
    print(String(err), "bad");
  } finally {
    $("self").disabled = false;
  }
}

// ---- The editor: a transparent text field over the colored text ----

function number(text) {
  const count = text.split("\n").length;
  const bad = mistake?.line && mistake.path === open.path ? mistake.line : 0;
  lines.replaceChildren(...Array.from({ length: count }, (_, i) => {
    const line = document.createElement("div");
    line.textContent = i + 1;
    if (i + 1 === bad) line.className = "bad";
    return line;
  }));
  lines.parentElement.style.setProperty("--digits", Math.max(2, String(count).length));
}

function show() {
  const text = code.value;
  const at = mistake?.line && mistake.path === open.path ? text.split("\n").slice(0, mistake.line - 1).reduce((n, l) => n + l.length + 1, 0) : -1;
  const end = at < 0 ? -1 : (text + "\n").indexOf("\n", at);
  paint.replaceChildren();
  let mark = null;
  // Adds text, and marks the part of it in the line of the mistake.
  const add = (from, to, kind) => {
    for (const cut of [at, end]) {
      if (cut > from && cut < to) return add(from, cut, kind), add(cut, to, kind);
    }
    if (from === to) return;
    const span = document.createElement("span");
    if (kind) span.className = kind;
    span.textContent = text.slice(from, to);
    if (from >= at && to <= end) {
      if (!mark) paint.append(mark = document.createElement("mark"));
      mark.append(span);
    } else paint.append(span);
  };
  let last = 0;
  color(text, 0, false, (from, to, kind) => {
    add(last, from);
    add(from, to, kind);
    last = to;
  });
  add(last, text.length);
  paint.append("\n");
  number(text);
  follow();
}

function follow() {
  lines.scrollTop = paint.scrollTop = code.scrollTop;
  paint.scrollLeft = code.scrollLeft;
}

let timer;
function changed() {
  open.text = code.value;
  version++;
  mistake = null;
  show();
  clearTimeout(timer);
  timer = setTimeout(check, 150);
}

code.addEventListener("input", changed);
code.addEventListener("scroll", follow);
document.addEventListener("keydown", (e) => {
  if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) {
    e.preventDefault();
    run();
  }
});
status.addEventListener("click", () => { // goes to the mistake
  if (!mistake?.line) return;
  const file = files.find((f) => f.path === mistake.path);
  if (file && file !== open) turnTo(file);
  const before = code.value.split("\n").slice(0, mistake.line - 1).join("\n").length + (mistake.line > 1 ? 1 : 0);
  code.focus();
  code.setSelectionRange(before + mistake.col - 1, before + mistake.col - 1);
});
$("run").addEventListener("click", run);
$("stop").addEventListener("click", () => { stop(); print("Stopped", "note"); });
$("self").addEventListener("click", compileItself);

// ---- Files ----

function turnTo(file) {
  open = file;
  code.value = file.text;
  code.scrollTop = code.scrollLeft = 0;
  show();
  tabs();
}

function button(text, label, click) {
  const b = document.createElement("button");
  b.textContent = text;
  if (label) b.title = b.ariaLabel = label;
  b.addEventListener("click", click);
  return b;
}

function tabs() {
  if ($("files").querySelector("input")) return; // somebody is typing a name
  $("files").replaceChildren(...files.map((file, i) => {
    const tab = document.createElement("span");
    tab.classList.toggle("open", file === open);
    tab.classList.toggle("bad", file.path === mistake?.path);
    const name = button(file.path, "", () => file !== open && turnTo(file));
    if (file === open) name.ariaCurrent = "true";
    tab.append(name);
    name.title = "Double-click to rename";
    name.addEventListener("dblclick", () => rename(file, tab));
    if (i === 0) return tab;
    tab.append(button("×", `Remove ${file.path}`, () => remove(file)));
    return tab;
  }), button("+", "Add a file", add));
}

const free = (name, not) => !files.some((f) => f !== not && f.path === name);

function add() {
  let n = 2;
  while (!free(`part${n}.rit`)) n++;
  const file = { path: `part${n}.rit`, text: "" };
  files.push(file);
  turnTo(file);
  changed();
  rename(file, $("files").children[files.length - 1]);
}

function remove(file) {
  if (file.text.trim() && !confirm(`Remove ${file.path} and what is in it?`)) return;
  files = files.filter((f) => f !== file);
  turnTo(open === file ? files[0] : open);
  changed();
}

function rename(file, tab) {
  const input = document.createElement("input");
  input.value = file.path;
  input.ariaLabel = "Name of the file";
  tab.replaceChildren(input);
  input.focus();
  input.setSelectionRange(0, file.path.length - ".rit".length);
  let over = false;
  const end = (keeps) => {
    if (over) return;
    over = true;
    const name = input.value.trim().replace(/(\.rit)?$/, ".rit");
    input.remove();
    if (keeps && /^[\w-]+\.rit$/.test(name) && free(name, file) && name !== file.path) {
      file.path = name;
      changed();
    }
    tabs();
    code.focus();
  };
  input.addEventListener("blur", () => end(true));
  input.addEventListener("keydown", (e) => {
    if (e.key === "Enter") end(true);
    if (e.key === "Escape") end(false);
  });
}

// ---- Examples ----

const examples = {
  Candles: ["candles.rit"], Shapes: ["shapes.rit"], Omens: ["omens.rit"], Primes: ["primes.rit"],
  Fireflies: ["fireflies.rit"], "Moon (two files)": ["moon/main.rit", "moon/phases.rit"], "Coven (waiting)": ["coven.rit"], "Circle (learning)": ["circle.rit"],
};
for (const name in examples) example.add(new Option(name));
async function openExample() {
  const list = examples[example.value];
  const texts = await Promise.all(list.map((path) => fetch("programs/" + path).then((res) => res.text())));
  if (list !== examples[example.value]) return; // another one was chosen meanwhile
  files = list.map((path, i) => ({ path: i === 0 ? "main.rit" : path.split("/").at(-1), text: texts[i].replaceAll("\r\n", "\n") }));
  mistake = null;
  turnTo(files[0]);
  changed();
}
example.addEventListener("change", openExample);
openExample();
