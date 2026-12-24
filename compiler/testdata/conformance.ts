// This file is TypeScript. The test translates its keywords to ritual, compiles it to
// wasm, runs the same source directly in Node, and compares the output.

// numbers and operators
console.log(1 + 2 * 3 - 4 / 8, (1 + 2) * 3, 2 ** 3 ** 2, (-2) ** 2, 0.1 + 0.2, 1e21, 1e400, .5, 0xff, 0b101, 1_000);
console.log(7 % 3, -7 % 3, 7 % -3, 5.5 % 2, -5.5 % 2, 1 % 0, 1e300 % 7, 5 % Infinity, 1 / (-4 % 2), 9007199254740991 % 10);
console.log(5 & 3, 5 | 3, 5 ^ 3, ~5, 1 << 31, -8 >> 1, -8 >>> 28, 1 << 33, 4294967297 | 0, 1e20 | 0, -1e20 | 0, NaN | 0, Infinity | 0, -1.9 | 0);
console.log(1 < 2, 2 <= 2, 3 > 4, NaN === NaN, NaN !== NaN, NaN < 1, 1 === 1, true === false, -0 === 0);
console.log(10 - 2 - 3, 100 / 10 / 2, 1 + 2 < 4 === true, -3 + +4, - -5);

// strings
const hello = "héllo \u{1F600} \x41\t\"q\"";
console.log(hello, hello.length, hello.charCodeAt(1), hello[0], hello.charCodeAt(999), "ab".charCodeAt(NaN), "ab".charCodeAt(-0.5));
console.log("a" + 1 + 2, 1 + 2 + "a", "x" + true, "" + 0.1, "" + -0, `t ${1 + 1} ${`nested ${"}"}`} end`, `${1}${2}`, `multi
line`);
console.log("a" < "b", "a" < "B", "abc" < "abd", "ab" < "abc", "" < "a", "a" >= "a", "ab" === "a" + "b", "a" !== "b");
console.log("abcdef".substring(1, 3), "abcdef".substring(4, 2), "abcdef".substring(-1, 99), "abcdef".substring(2), "abc".substring(NaN, 1) + "|");
console.log(String(12) + String(false) + String("s"));

// truthiness and short circuit
function show(tag: string, v: boolean): boolean { console.log("eval", tag); return v; }
if (show("a", false) && show("b", true)) console.log("no");
if (show("c", true) || show("d", true)) console.log("yes");
console.log(0 || 5, 3 && 4, "" || "dflt", "x" && "y", !0, !"", !"a", !NaN, !!3);
if ("s" && 1 || false) console.log("mixed condition");
let truthy = 0;
if (NaN) truthy++; if (-0) truthy++; if ("") truthy++; if ([]) truthy += 10; if (-1) truthy += 100;
console.log(truthy, 1 ? "t" : "f", 0 ? 1 : NaN ? 2 : 3);

// variables, scopes and assignment expressions
let a = 1, b = 2;
{ let a = 10; a += b; console.log(a); }
a = b = 7;
console.log(a, b, a++, ++a, a--, --a, a += 5, a -= 1, a *= 2, a /= 4, a %= 4, a **= 3);
let bits = 5; bits <<= 3; bits |= 1; bits ^= 8; bits &= 61; bits >>= 1; console.log(bits, bits >>>= 1);
let text = "x"; text += 1; text += true; text += "!"; console.log(text);
for (let i = 0; i < 2; i++) { let fresh = 0; fresh++; console.log("fresh", fresh); }

// control flow
let trace = "";
for (let i = 0; i < 10; i++) { if (i === 2) continue; if (i === 6) break; trace += i; }
let w = 0;
while (true) { w++; if (w % 2) continue; if (w > 7) break; trace += "w" + w; }
do { w--; if (w === 5) continue; trace += "d" + w; } while (w > 3);
for (let i = 0; i < 3; i++) for (let j = 0; j < 3; j++) { if (j > i) break; trace += `(${i},${j})`; }
let forever = 0;
for (;;) { if (++forever > 4) break }
console.log(trace, forever)

// no semicolons
let q = 1
let r = q
+ 2
q
++r
console.log(q, r)

// arrays
const nums: number[] = [];
for (let i = 0; i < 100; i++) nums.push(i * i);
console.log(nums.length, nums[99], nums.push(5), nums.pop(), nums.length);
nums[3] += 0.5; nums[4]++; ++nums[5]; nums[nums.length] = -1;
console.log(nums[3], nums[4]--, nums[4], --nums[5], nums[100], nums.length, (nums[0] = 42) + 1);
const words = ["b", "a", "c"], grid = [[1, 2], [3, 4, 5]], flags = [true, false];
for (let i = 1; i < words.length; i++) for (let j = i; j > 0 && words[j - 1] > words[j]; j--) {
  const t = words[j]; words[j] = words[j - 1]; words[j - 1] = t;
}
console.log(`${words} ${grid} ${flags} ${[]} ${[0.5, NaN]}`, grid[1][2], grid.length);
grid[0].push(9); grid[1][0] *= 100; flags[1] = true;
console.log("" + grid, "" + flags, grid[0] === grid[0], [1] === [1]);
const growing = [1, 2, 3];
for (const g of growing) { if (g < 3) { growing.push(g + 10); continue; } if (g > 11) break; trace = trace + g; }
console.log(trace.length, "" + growing);
// the right-hand side reallocates the array being assigned to
function grow(list: number[]): number { for (let i = 0; i < 50; i++) list.push(i); return 7; }
const moved = [1]; moved[0] = grow(moved); console.log(moved[0], moved.length);
const moved2 = [1]; moved2[0] += grow(moved2); console.log(moved2[0]);
const self = [1]; self.push(self.push(5)); console.log("" + self);

// functions
function fact(n: number): number { return n <= 1 ? 1 : n * fact(n - 1); }
function isEven(n: number): boolean { if (n === 0) return true; else return isOdd(n - 1); }
function isOdd(n: number): boolean { if (n === 0) return false; return isEven(n - 1); }
function collatz(n: number): number { let steps = 0; while (true) { if (n === 1) return steps; n = n % 2 ? 3 * n + 1 : n / 2; steps++; } }
function pair(x: number, y: string): string[] { return ["" + x, y]; }
function quiet(n: number): void { if (n > 0) return; console.log("loud"); }
let counter = 0;
function next(): number { counter++; return counter; }
console.log(fact(20), fact(25), isEven(101), collatz(27), "" + pair(1, "z"), next() - next() * next());
quiet(1); quiet(0);

// Math
console.log(Math.sqrt(2), Math.floor(-1.5), Math.ceil(1.2), Math.trunc(-1.7), Math.abs(-3), Math.round(2.5), Math.round(-2.5));
console.log(Math.min(3, 1, 2), Math.max(1, NaN), Math.max(4), Math.PI, Math.sin(1), Math.atan2(1, 2), Math.pow(2, 0.5), Math.hypot(3, 4));

// memory growth
let big = "0123456789abcdef";
for (let i = 0; i < 14; i++) big += big;
console.log(big.length, big[big.length - 1]);
let sum = 0;
const many: number[] = [];
for (let i = 0; i < 300000; i++) many.push(i);
for (const m of many) sum += m;
console.log(sum);
