// Functions that examples/demo.rit summons with: summon ritual ... from "./page.js"
const log = document.getElementById("log");
const ctx = document.getElementById("canvas").getContext("2d");

export function tell(line) {
  log.textContent += line + "\n";
}

// An oracle thinks for a while, and does not always answer.
export async function consult(oracle) {
  await new Promise((resolve) => setTimeout(resolve, 200 + Math.random() * 900));
  if (Math.random() < 0.4) throw new Error(`${oracle} stays silent`);
  const answers = ["yes", "no", "not before the moon is full"];
  return answers[Math.floor(Math.random() * answers.length)];
}

export function clear() {
  ctx.clearRect(0, 0, ctx.canvas.width, ctx.canvas.height);
}

export function circle(x, y, radius, hue) {
  ctx.fillStyle = `hsl(${hue} 75% 55%)`;
  ctx.beginPath();
  ctx.arc(x, y, radius, 0, Math.PI * 2);
  ctx.fill();
}
