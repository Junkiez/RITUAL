# Graphics card and pictures

Big matrix multiplications (`@`) and chants with `@gpu` can run on the graphics card, through WebGPU. It is off unless you ask for it:

| | off (default) | where it is faster | always; an error if there is none |
|---|---|---|---|
| Browser, for a build | | `ritual build net.rit -gpu auto` | `-gpu on` |
| Browser, for one page | `import "./net.js?gpu=off"` | `?gpu=auto` | `?gpu=on` |
| `ritual run` | | `-gpu auto` | `-gpu on` |
| Service in a realm | `"accelerator": "off"` | `"auto"` | `"webgpu"` |
| Go | | `host.Options{Accelerator: gpu.Default}` | and `AlwaysAccelerate: true` |

- **What runs there:** multiplications of about 60 × 60 × 60 and more, and [chants of your own](#chants-of-your-own). What follows a multiplication goes there as well, such as `gelu(x @ w) + x`,
  `softmax`, `transpose`, `permute`, `sum` along a direction or `attention`: every operation on whole vectors and matrices of floats. Small or single ones stay on the processor, and so do lists that are too large for the card.
- **The program does not wait** for these operations. They are sent in batches, and their results stay on the card until the program needs a number of them, such as in `x[0, 0]`, `tell(x)` or `sum(x)`.
  So a program is fastest if it does not look at results in between. `gradient`, `descend` and `adam` work there as well, also [through your own chants](#learning-through-chants).
- **Your own chants** are sent without waiting too, once one has worked there. If one adds to a variable from outside, the program waits when it needs that variable, so it helps to look at totals late.
  If the card then finds something that only the processor can do,
  such as an index outside of a list, the processor takes the lists as they were and does the chants again, in order. So results are the same, but the error of such a chant may come after later lines of `tell`.
- **If the card fails,** the processor does the work. If results get lost that were only there, the program stops with an error.
- **"auto"** tries both a few times for each size of a multiplication, and then takes the faster one.
- **Results** can differ from those of the processor in the last digits, because the card adds in another order. Numbers below 1e-38 become 0 there.
- **Browsers** need a page that is cross-origin isolated, as for several cores. Node has no WebGPU, so `auto` uses the processor there.
- **Go** uses no browser. It loads [wgpu-native](https://github.com/gfx-rs/wgpu-native/releases/tag/v27.0.4.0) 27.0.4, a library of 9 MB, into its own process: download it for your system and put
  `wgpu_native.dll`, `libwgpu_native.so` or `libwgpu_native.dylib` beside the program or into a folder in `PATH`, or set `WGPU_NATIVE_PATH` to the file. With `go run`, only the last two work.
  On Linux and macOS, build ritual with `CGO_ENABLED=0`. Only Windows is tested.
- **Memory in Go:** nothing if it is off. All programs and services share one device, which takes about 175 MB on Windows with an Intel Iris Xe, plus room for the matrices, which is given back
  10 seconds after the last use as far as the driver allows. It does not count for `memoryMB`.

Milliseconds for n × n × n, copying included, on a laptop (i5-11320H with 4 cores, Iris Xe):

| n | Go, 1 core | Go, 8 threads | Go, card | Browser, 8 threads | Browser, card |
|---|---|---|---|---|---|
| 256 | 3 | 1.0 | 0.6 | 0.5 | 3.0 |
| 512 | 27 | 6 | 4 | 3 | 7 |
| 1024 | 216 | 45 | 13 | 21 | 19 |
| 2048 | 1750 | 326 | 93 | 153 | 110 |

A transformer with 6 layers, 512 numbers for each of 256 tokens and 8 heads, on the same laptop in Go: 550 ms for all tokens with 4 cores, and 61 ms on the card. In Chrome it is 260 ms and 91 ms.
A step of learning, with 3 million weights in 4 layers and 128 tokens: 184 ms with 4 cores and 37 ms on the card in Go, 100 ms and 70 ms in Chrome.

## Chants of your own

Put `@gpu` in front of a chant to say that its rounds may run at the same time. The compiler then writes a shader for it, and the chant runs on
the graphics card if the program may use one, as in the table above. Otherwise it is a usual chant.

```ts
ritual bounce(p: Particle) { ask (p.place.y < 0) p.speed.y *= -1; }

ritual step(all: Particle[], dt: float) {
  @gpu
  chant (immortal p of all) {      // each p is a round of its own
    p.speed.y -= gravity * dt;     // what comes from outside is the same for all of them
    p.place += p.speed * dt;
    bounce(p);
  }
}
```

The program goes on when the chant is over, so there is nothing to wait for, and it works anywhere: in a curse, for example, or under `bury`.
A drawing loop can work through a list that curses add to, which is better than starting a chant in each of them.

The lists stay on the card: the next chant with `@gpu` finds them there, and they only come back when the program looks at them, or
hands them to JavaScript or Go. That goes by what a statement mentions: reading `p.mass` gets the masses of all lists of particles back, but
not their places. So a program is quickest if it does everything in between with `@gpu` as well and only looks at the result.

It pays off if a round has a lot to do, or if several chants follow each other. In `examples/galaxy` every star pulls every other one
(`ritual build examples/galaxy/galaxy.rit`, then `ritual serve examples/galaxy`). Milliseconds for a step in the browser, on the same laptop:

| stars | one core | graphics card |
|---|---|---|
| 2,000 | 13 | 10 |
| 8,000 | 201 | 12 |
| 16,000 | 805 | 23 |

With `auto`, a program tries both for each chant and about the same number of rounds, and then takes the faster one.

`@gpu` never changes what a program does, so nothing about it is an error. What cannot go to the graphics card gets a warning, in the editors
too, and the chant runs on the processor. If the reason is inside of a ritual that the chant calls, the warning is at the call.

- **A round changes only what is its own:** the archetype it got, and its own place in other lists, such as `out[i]`, `out[i * 4 + 1]` or
  `picture[y, x]`. With `total += x` or `-=`, all rounds can add to a variable from outside; it has its value after the last one.
- **Rounds can add to any place** of a list of `float`, `int` or small vectors: `cells[where(p)] += p.mass` counts what is in each cell. If one
  round does that, no round may use the list in another way.
- **It reads what no round changes.** To look at neighbours that change as well, read from one list and write into another.
- **What fits:** `float`, `int`, `thuth`, glyphs, small vectors, `float4x4`, and archetypes of these; `ask`, chants inside, `Math` and rituals of yours.
- **What does not:** words, tomes, spirits, new lists, `tell`, `doom`, `falter`, `banish` from the chant itself, rituals from JavaScript, and those
  that call themselves. Nor changes that a curse watches, or a ward that dooms.
- **Numbers** have 64 bits and the graphics card has 32, so a field or list that a round uses has to hold `float` or `int`. A `number` that is only
  a step in between is fine, but has 32 bits there, so results can differ after about 6 digits. It stays a whole number as long as only whole
  numbers get into it, which is what an index needs: make sizes from outside `int`. `NaN` and `Infinity` are not reliable there.
- **If something goes wrong there,** nothing of it counts and the processor does the chant: an index beyond the end, for example, which then gives
  the usual error, or a whole number over 2 billion. The same goes for a list that has an archetype twice. After three such times, a chant stays
  on the processor, and there is a message in the console, or in `host.Options.Warn`.
- **If the card itself fails** while results are only there, they are lost. The program ends with an error then, and has to be started again.
- **How many lists:** at least 7, counting each one with archetypes as one list. If a chant uses more than the card allows, the processor does it.
- Chants over a list or a range can go there, and `chant (mortal i = 0; i < n; i++)` if nothing else changes `i`. With `i += 4`, `out[i]` to
  `out[i + 3]` belong to a round.

- **Rows and columns:** with one chant right inside of the other, as in `@gpu chant (immortal y := range(m.rows)) chant (immortal x := range(m.columns)) m[y, x] = ...`,
  each `x` becomes a round of its own, because the card is only fast with thousands of them. That works if a round only changes `m[y, x]`, if the inner range is the same for every `y`,
  and if there is nothing after the inner chant, no `banish` and no total. Otherwise, there is a round for each `y`.

### Learning through chants

A `gradient` goes through chants with `@gpu` on the card too. The compiler writes a second shader for the way back, in which each round goes back over its own steps:

```ts
archetype Bump { at: float3, wide: float }

ritual loss(b: Bump, places: float3[], wanted: float[]): number {
  mortal sum = 0;
  @gpu chant (immortal i, p of places) {
    immortal d = p - b.at;
    sum += (Math.exp(-(d @ d) * b.wide) - wanted[i]) ** 2;
  }
  give sum;
}
immortal g = gradient(loss(bump, places, wanted));
```

- Chants inside, `ask` and rituals of yours work. What is learned may come from variables and fields outside, or from lists of `float`, small vectors, `float4x4`
  and archetypes. Rounds may work out one matrix from others, such as `turn @ bones[i]`. Results may go to totals and to lists of `float`, small vectors and archetypes.
- **Lists that change:** a chant may read a list and change it, and what it reads may change later in the gradient. The card then keeps a copy of how it was before
  the chant, until the way back is done. That takes memory for every such chant, so many steps over a large list need a lot of it.
- A step of learning with chants like this takes 30 ms on the card and 245 ms on one core in Go, and 39 ms and 103 ms in the browser.

### Neighbours

`neighbours` finds what is near a place without looking at everything, for liquids, flocks and the like:

```ts
immortal near = neighbours(places, 0.5);       // float3[] or float2[], and how far "near" is

ritual step() {
  near.renew(places);                          // after they have moved
  @gpu chant (immortal i, p of places) {
    mortal push = float3(0);
    chant (immortal j of near.around(p)) ask (j !== i) push += p - places[j];
    pushes[i] = push;
  }
}
```

- `around(place)` works with any place, and also with `map`, `filter`, `some` and the like. It includes the place itself if that is one of them.
- The order of what it finds is not always the same on the card, so sums can differ in their last digits.
- 100,000 places with 10 neighbours each, looked at anew, pushed and moved: 18 ms on the card, 556 ms on one core.

## Pictures

A `vision` is a picture. Chants with `@gpu` draw it on the graphics card, and it goes to the page from there, without a way through the memory
of the program. Without a card, the processor draws the same picture.

```ts
immortal sky = vision(800, 600);               // starts out black

reveal ritual draw() {
  sky.clear(float4(0.03, 0.02, 0.05, 1));      // red, green, blue and 1, each from 0 to 1
  @gpu chant (immortal i, p of place) {
    sky.dot(p.xy, 4, float4(1, 0.6, 0.3, 0.5)); // where, how wide, and the color; the last number is how bright
  }
  behold(sky);                                 // shows it
}
```

```js
import { draw, showOn } from "./sky.js";
showOn(document.querySelector("canvas"));      // once; every behold() shows its picture there
draw();
```

- **Dots** are soft at the edge and add their light to what is there, so the order does not matter. `(0, 0)` is the upper left corner, and `wide` is
  at least 2 pixels. What is outside of the picture is left out.
- **Shapes** have smooth edges, and cover what is there as much as the last number of the color says:

  ```ts
  sky.line(float2(10, 10), float2(90, 40), 3, gold);      // from, to, how wide, color
  sky.circle(float2(50, 50), 20, gold);                   // with a number at the end only the edge, that wide
  sky.rectangle(float2(10, 60), float2(80, 30), gold, 2); // the upper left corner and the size
  sky.text(float2(20, 20), 24, "Moon: 12%\nStars: 9", gold);
  sky.stamp(photo, float2(0, 0), float2(64, 64));         // another vision, as large as you like
  sky.circle(float2(50, 50), 20, gold, "add");            // or "multiply", "lighten" or "cover"
  ```
- **Text** has the letters of ASCII, drawn as strokes, so that they fit every size. `sky.textWide("Moon", 24)` tells how wide it will be. For
  other letters or fonts, draw them on a canvas in JavaScript and `stamp` that.
- **Many shapes:** each one drawn on the card is a job of its own there. In a chant with `@gpu`, all lines, circles, rectangles and dots together
  are only a few jobs, and look as if they were drawn one after the other: 300 big circles take 4 ms instead of 340 ms. `text`, `stamp`, `clear` and pixels
  that get a color, as in `sky[y, x] *= 0.5`, can be among them. Chants inside may draw as many shapes as they like; if that number is not fixed, the card
  counts them first.
- **The processor does such a chant** if a round looks at the picture that the chant draws on, stamps more than 3 different pictures, or draws words that are more than
  written ones, whole numbers and those from variables, lists and fields: `Math.round(x)` can be in a text, but `x / 3` cannot. There is a warning then.
- **Smooth reading:** `photo.at(x, y)` is the color at any place, mixed from the 4 pixels around it. That is a texture: chants on the card can use it, for example
  `@gpu chant (immortal y := range(sky.high)) chant (immortal x := range(sky.wide)) sky[y, x] = photo.at(x / 2, y / 2);`.
- **Photos:** wherever a program expects a `vision`, JavaScript may give an `ImageBitmap`, `ImageData`, a canvas, `<img>` or `<video>`: `use(await createImageBitmap(file))`.
  In Go it is any `image.Image`, and `host.Picture(value)` makes one of a vision. With files, `summon ritual read(path: words): vision falters words;` reads a
  PNG, JPEG or GIF, and `write("sky.png", sky)` saves one, also as `.jpg`.
- **Pixels:** `sky[y, x]` reads and changes one, as a `float4`. For effects over all of them, `chant (immortal i, c of sky.pixels)` has a round for each,
  and so do `chant (immortal y := range(sky.high)) chant (immortal x := range(sky.wide))` together. A chant that adds dots cannot do anything else with the same picture.
- `sky.wide` and `sky.high` are its size. For another size, make another vision.
- **`behold`** needs nothing on the other side: until there is a canvas, only the last picture is kept. `showOn` sets the size of the canvas,
  which must not be in use for something else. If pictures come faster than the page can show them, some are left out.
- **In Go**, `host.Options{Behold: func(picture *image.RGBA) { }}` gets them, and `ritual run sky.rit -picture sky.png` saves the last one.
- Looking at a pixel in between, or changing one without `@gpu`, brings the picture back from the card, which takes a few milliseconds.

### Triangles

`witness` finds which triangle is in front in every pixel. With a card, its own hardware for triangles does that, all of them in one go. The colors
are up to you: a chant with `@gpu` looks at what was seen, with any lights and pictures you like.

```ts
immortal seen = vision(800, 600);
immortal corners: float4[] = places.map(_ => float4(0)); // three after another are a triangle

immortal camera = perspective(1, 800 / 600, 0.1, 100) @ lookAt(float3(0, 2, 8), float3(0), float3(0, 1, 0));
@gpu chant (immortal i, p of places) corners[i] = camera @ float4(p, 1);
seen.witness(corners);

@gpu chant (immortal y := range(sky.high)) chant (immortal x := range(sky.wide)) {
  immortal s = seen[y, x];
  ask (s.x < 0) sky[y, x] = night;             // no triangle here
  else {
    immortal light = Math.max(normalize(share(normals, s)) @ sun, 0.1);
    immortal at = share(textures, s);          // one float2 for each corner
    sky[y, x] = photo.at(at.x * photo.wide, at.y * photo.high) * light;
  }
}
```

- **A pixel of `seen`** has the number of its triangle or -1, how much it has of the second and of the third corner, and how far away it is, from 0 to 1.
  `share(list, s)` mixes what the three corners have in a list of numbers or small vectors.
- Both sides of a triangle can be seen, and corners may be behind the camera. Each `witness` starts anew, so all triangles go into one list.
- **Shadows:** witness the same triangles from the sun into another vision, and compare how far away they are.
- At the edges, a few pixels may differ between the card and the processor. A picture can be up to 8192 pixels wide and high on the card.
- 16,000 triangles in 640 × 480 pixels, moved, found and colored, took 4 ms on the card and 24 ms on one core.

### Rays

`scene` sorts triangles so that rays find them quickly. That is for shadows, mirrors, light that comes from everywhere, or what is under the mouse:

```ts
immortal world = scene(corners);               // float3[], three after another are a triangle

@gpu chant (immortal y := range(sky.high)) chant (immortal x := range(sky.wide)) {
  immortal way = normalize(float3((x - 400) / 500, (300 - y) / 500, -1));
  immortal s = world.trace(eye, way);          // like a pixel of witness(): triangle or -1, shares of two corners, how far
  ask (s.x < 0) sky[y, x] = night;
  else {
    immortal at = eye + way * s.w;
    immortal up = normalize(share(normals, s));
    immortal light = world.blocked(at + up * 0.001, sun, 1000) ? 0.1 : Math.max(up @ sun, 0.1);
    sky[y, x] = float4(light, light, light, 1);
  }
}
```

- `blocked(from, way, far)` only tells whether something is in between, which is faster. Start a bit above the triangle, or it is in its own way.
- `world.move(corners)` moves the triangles, which takes 8 ms for 80,000 of them. `scene` itself takes about half a second for that many, on one core.
- This does not use special hardware for rays, which WebGPU does not have. 640 × 480 pixels with a ray each and one more for the shadow, in a scene of 80,000 triangles:
  8.5 ms on the card, 335 ms on one core.

### How fast

Milliseconds in the browser for a picture of 1280 × 720 pixels: clearing it, dots that are 5 pixels wide, and showing it.

| dots | one core | graphics card |
|---|---|---|
| 8,000 | 12 | 8 |
| 100,000 | 47 | 13 |
| 500,000 | 195 | 28 |

`examples/galaxy` draws its stars like that.

## Mouse and keyboard

They belong to the page, so a program summons them like anything else from JavaScript. Copy `examples/candles/page.js` next to your program:

```ts
summon ritual pressed(key: words): thuth from "./page.js";  // "w", "1", "up", "space", "shift"
summon ritual mouse(): float2 from "./page.js";             // in pixels of the picture
summon ritual dragged(): float2 from "./page.js";           // how far since the last time
summon ritual clicked(): thuth from "./page.js";            // since the last time, without dragging
summon ritual size(): float2 from "./page.js";              // how large the picture should be

reveal ritual draw(seconds: float) { /* … */ behold(sky); }
```

The page starts it with `play(canvas, draw)`, which calls `draw` for every picture with the time since the last one:

```js
import { play } from "./page.js";
import * as game from "./game.js";

game.showOn(canvas);
play(canvas, game.draw, 800); // at most 800 pixels wide; the browser stretches it
```
