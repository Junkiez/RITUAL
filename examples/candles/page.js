// The mouse and the keyboard for a Ritual program. Take this file along to your own pages:
//
//   summon ritual pressed(key: words): thuth from "./page.js";   // "w", "1", "up", "space", "shift", "enter"
//   summon ritual mouse(): float2 from "./page.js";              // in pixels of the picture
//   summon ritual dragged(): float2 from "./page.js";            // how far since the last time
//   summon ritual clicked(): thuth from "./page.js";             // since the last time, without dragging
//   summon ritual size(): float2 from "./page.js";               // how large the picture should be
//
// The page itself calls play(canvas, draw), which calls draw(seconds) for every picture. With a third
// number, the picture is at most that wide, and the browser stretches it.

const down = new Set();
let at = [0, 0], picture = [1, 1], moved = [0, 0], far = 0, click = false;

export const pressed = (key) => down.has(key);
export const mouse = () => at;
export const size = () => picture;
export function dragged() {
  const out = moved;
  moved = [0, 0];
  return out;
}
export function clicked() {
  const out = click;
  click = false;
  return out;
}

export function play(canvas, draw, widest = Infinity) {
  // The canvas itself belongs to the graphics card once there is a picture on it.
  const fit = () => {
    const { clientWidth: wide, clientHeight: high } = canvas, scale = Math.min(devicePixelRatio, widest / wide);
    picture = [wide, high].map((n) => Math.max(1, Math.round(n * scale)));
  };
  fit();
  new ResizeObserver(fit).observe(canvas);

  // The place of a key counts and not its letter, so that "w a s d" are together on every keyboard.
  const name = (e) => e.code.replace(/^(Key|Digit|Arrow|Numpad)/, "").replace(/(Left|Right)$/, (side) => (e.code.startsWith("Arrow") ? side : "")).toLowerCase();
  addEventListener("keydown", (e) => {
    if (e.ctrlKey || e.metaKey || e.altKey || e.target.closest?.("input, select, textarea, button")) return;
    down.add(name(e));
    if (/^(Arrow|Space)/.test(e.code)) e.preventDefault(); // the page would scroll
  });
  addEventListener("keyup", (e) => down.delete(name(e)));
  addEventListener("blur", () => down.clear());

  const place = (e) => {
    const box = canvas.getBoundingClientRect();
    at = [(e.clientX - box.left) * picture[0] / box.width, (e.clientY - box.top) * picture[1] / box.height];
  };
  canvas.addEventListener("pointerdown", (e) => { canvas.setPointerCapture(e.pointerId); place(e); far = 0; });
  canvas.addEventListener("pointermove", (e) => {
    place(e);
    if (!e.buttons) return;
    moved = [moved[0] + e.movementX, moved[1] + e.movementY];
    far += Math.abs(e.movementX) + Math.abs(e.movementY);
  });
  canvas.addEventListener("pointerup", (e) => { place(e); if (far < 5) click = true; });

  let last = performance.now();
  requestAnimationFrame(function frame(now) {
    draw(Math.min((now - last) / 1000, 0.1)); // after a pause, nothing should jump
    last = now;
    requestAnimationFrame(frame);
  });
}
