// What the browser gives to the game: keys, mouse, a place for saved games, and loudspeakers.

const down = new Set();
let went = [], at = [0, 0], buttons = 0, clicked = 0, turned = 0, picture = [480, 270];

export const held = () => [...down];
export function typed() {
  const out = went;
  went = [];
  return out;
}
export function mouse() {
  const out = [at[0], at[1], buttons, clicked];
  clicked = 0;
  return out;
}
export function wheel() {
  const out = Math.sign(turned);
  turned = 0;
  return out;
}
export const size = () => picture;
export const chance = () => Math.random();

// ---- Saved games ----

const place = "hearthwood/";
export function keep(name, bytes) {
  let text = "";
  for (let i = 0; i < bytes.length; i += 4096) text += String.fromCharCode(...bytes.subarray(i, i + 4096));
  try {
    localStorage.setItem(place + name, btoa(text));
  } catch (err) {
    console.error("The game could not be saved:", err);
  }
}
export function kept(name) {
  try {
    return Uint8Array.from(atob(localStorage.getItem(place + name) ?? ""), (c) => c.charCodeAt(0));
  } catch {
    return new Uint8Array();
  }
}
export const lose = (name) => localStorage.removeItem(place + name);

// ---- Sound ----

// A browser stays silent until somebody has clicked. The sounds are made by a program of their own.
let audio = null, worker = null;
const made = new Map(), asked = new Set();
let now = { piece: "", source: null, gain: null }, wanted = "", loudness = 0.5;

function order(kind, name) {
  const key = `${kind} ${name}`;
  if (made.has(key) || asked.has(key)) return made.get(key);
  asked.add(key);
  worker.postMessage({ kind, name });
}

export function wakeSound() {
  if (audio) return void audio.resume();
  audio = new AudioContext();
  worker = new Worker(new URL("./worker.js", import.meta.url), { type: "module" });
  worker.onmessage = ({ data: { kind, name, samples, rate } }) => {
    const buffer = audio.createBuffer(1, samples.length, rate);
    buffer.copyToChannel(samples, 0);
    made.set(`${kind} ${name}`, buffer);
  };
  worker.postMessage({ kind: "all" });
}

export function play(name, loud) {
  if (!audio || audio.state !== "running" || loud <= 0) return;
  const buffer = order("sound", name);
  if (!buffer) return;
  const source = audio.createBufferSource(), gain = audio.createGain();
  source.buffer = buffer;
  source.playbackRate.value = 0.94 + Math.random() * 0.12; // never quite the same
  gain.gain.value = loud * loud;
  source.connect(gain).connect(audio.destination);
  source.start();
}

export function music(piece, loud) {
  if (!audio) return;
  if (loud !== loudness) {
    loudness = loud;
    now.gain?.gain.setTargetAtTime(loud * loud, audio.currentTime, 0.1);
  }
  wanted = piece;
  if (now.piece === piece) return;
  const buffer = order("music", piece);
  if (!buffer) return;
  // the old one fades while the new one begins
  if (now.source) {
    now.gain.gain.setTargetAtTime(0, audio.currentTime, 0.7);
    now.source.stop(audio.currentTime + 4);
  }
  const source = audio.createBufferSource(), gain = audio.createGain();
  source.buffer = buffer;
  source.loop = true;
  gain.gain.setValueAtTime(0, audio.currentTime);
  gain.gain.setTargetAtTime(loud * loud, audio.currentTime + 0.4, 0.8);
  source.connect(gain).connect(audio.destination);
  source.start();
  now = { piece, source, gain };
}

// ---- The canvas ----

// The picture has about 270 lines, and each of its pixels is a square of whole pixels of the screen.
export function start(canvas, draw, leave) {
  let times = 1;
  const fit = () => {
    const ratio = devicePixelRatio, wide = Math.floor(innerWidth * ratio), high = Math.floor(innerHeight * ratio);
    times = Math.max(1, Math.round(Math.min(high / 270, wide / 460)));
    while (times > 1 && (wide / times < 456 || high / times < 240)) times--;
    picture = [Math.ceil(wide / times), Math.ceil(high / times)];
    canvas.style.width = `${picture[0] * times / ratio}px`;
    canvas.style.height = `${picture[1] * times / ratio}px`;
  };
  fit();
  addEventListener("resize", fit);

  // The place of a key counts for walking, and its letter for writing.
  const names = { KeyW: "w", KeyA: "a", KeyS: "s", KeyD: "d", Space: " " };
  const name = (e) => names[e.code] ?? (e.code.startsWith("Digit") ? e.code.slice(5) : e.key.toLowerCase());
  const keys = new Map(); // what a key was called when it went down
  addEventListener("keydown", (e) => {
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    wakeSound();
    const n = name(e);
    if (["Tab", "Space", "ArrowUp", "ArrowDown", "ArrowLeft", "ArrowRight", "Backspace", "Slash", "Quote"].includes(e.code)) e.preventDefault();
    if (!e.repeat || n === "backspace") went.push(n);
    keys.set(e.code, n);
    down.add(n);
  });
  addEventListener("keyup", (e) => { down.delete(keys.get(e.code)); down.delete(name(e)); });
  const letGo = () => { down.clear(); buttons = 0; };
  addEventListener("blur", letGo);

  const point = (e) => {
    const box = canvas.getBoundingClientRect();
    at = [(e.clientX - box.left) * picture[0] / box.width, (e.clientY - box.top) * picture[1] / box.height];
  };
  canvas.addEventListener("pointerdown", (e) => {
    wakeSound();
    canvas.setPointerCapture(e.pointerId);
    point(e);
    clicked |= e.button === 2 ? 2 : 1;
    buttons = e.buttons;
  });
  canvas.addEventListener("pointermove", (e) => { point(e); buttons = e.buttons; });
  canvas.addEventListener("pointerup", (e) => { point(e); buttons = e.buttons; });
  canvas.addEventListener("pointercancel", letGo);
  canvas.addEventListener("contextmenu", (e) => e.preventDefault());
  canvas.addEventListener("wheel", (e) => { turned += e.deltaY; e.preventDefault(); }, { passive: false });
  addEventListener("pagehide", leave);
  document.addEventListener("visibilitychange", () => {
    if (!document.hidden) return void audio?.resume();
    letGo();
    leave();
    audio?.suspend();
  });

  let last = performance.now();
  const next = (time) => {
    draw((time - last) / 1000);
    last = time;
    requestAnimationFrame(next);
  };
  requestAnimationFrame(next);
}
