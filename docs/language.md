# The language

The syntax is a subset of JavaScript, plus TypeScript-style annotations, with some words of its own:

| JavaScript | ritual |
| --- | --- |
| `function` | `ritual` |
| `return` | `give` |
| `const` | `immortal` |
| `let`, `var` | `mortal` (block-scoped) |
| `if` | `ask` |
| `while`, `for` | `chant` |
| `break` | `banish` |
| `export` | `reveal` in front of a declaration |
| `declare` | `summon` |
| `string` | `words` |
| `boolean` | `thuth` |
| `true`, `false` | `yes`, `no` |
| `enum` | `glyph` |
| `class` | `archetype` (fields only, no methods yet) |
| `structuredClone(x)` | `mirror(x)` |
| `JSON.stringify(x)` | `imprint(json, x)` |
| `JSON.parse(text)` | `reveal(json, text)` |
| `new` | `evoke` |
| `throw` | `doom`, or `falter` if the caller can handle it |
| `catch` | `salvage` |
| `finally` | `bury` |
| `async`, `await` | nothing: a ritual waits by itself |
| `setTimeout` | `slumber(ms)` |
| `Promise.all`, `Promise.any` | `coven`, `clash` |
| decorators | `enchantment`, `ward` |
| `@deprecated` | `@relic` |
| reactive effects | `curse` |

`sign` is reserved for events, and does nothing yet.

Everything is statically typed:

- **Types:** `number` (f64), `thuth` (`yes` or `no`), `words` (UTF-16 text), and arrays such as `number[]` or `words[][]`.
- **Whole numbers:** `int` has 32 bits, from -2147483648 to 2147483647, and starts over at the end. It is quicker than a `number` for
  counting and for places in arrays that you calculate: `chant (mortal i: int = 0; i < n; i++)`, `list[y * across + x]`.
  - `+ - * % & | ^ << >>` of two ints give an int, and so do `Math.min`, `max` and `abs`. `/` gives a `number`, because 5 / 2 is 2.5;
    storing it in an `int` cuts the fraction off. `x % 0` is 0.
  - The same goes for `float`: two of them calculate with 32 bits, also for `/`, `Math.sqrt`, `Math.sin`, `Math.exp` and the like. With a `number`, the result is a `number`.
  - Numbers that you write adapt: `i + 1` is an int and `x * 0.5` a float. So does an `immortal` that only stands for one, and a `length` next to an int.
  - An `immortal` without a type is an int or float if its value is. A `mortal` without a type is a `number`, so write `mortal i: int = 0`.
- **Inference:** variables take the type of their initializer. Parameters default to `number`. So does the
  result of a function that returns a value; annotate anything else: `ritual isOdd(n): thuth`.
- **Statements:** `mortal`, `immortal`, `ask`/`else`, `chant`, `do`/`chant`,
  `banish`, `continue`, `give`, and top-level `ritual`s. Semicolons are optional.
- **Loops:** `chant` covers all of them, like `for` in Go:

  ```ts
  chant (left > 0) { }                  // while a condition holds
  chant (mortal i = 0; i < 10; i++) { }  // counting; each part may be empty
  chant (immortal x := list) { }        // over an array; "of" means the same
  chant (immortal i, x := list) { }     // with the index
  chant (immortal i := range(10)) { }   // from 0 to 9; also range(from, to) and range(from, to, step)
  chant { }                             // until banish or give
  ```

  With one name, it is the element, not the index as in Go.
- **Flows:** functions that work on arrays and ranges:

  ```ts
  immortal names = people.filter(p => p.age > 18).map(p => p.name);
  immortal total = range(1, 101).reduce((sum, n) => sum + n, 0);
  immortal table = matrix[8, 8].map((_, row, column) => row * column);
  ```

  - `map`, `filter`, `reduce`, `some`, `every`, `findIndex` and `sum(…)`. The function gets the element and its index; instead of one,
    give the name of a ritual: `places.map(double)`. After `=>` comes one expression.
  - The compiler makes one loop of a whole flow, without calls and without arrays in between. So it is as fast as a loop written by hand,
    also with a `chant` over it, or if you only ask for its `length`.
  - Each element goes all the way before the next one starts, and `some`, `every` and `findIndex` stop as soon as they know.
    This only matters for functions that change or print something.
  - `map` on a `float[]` or `half[]` gives the same type, and so does an `int[]` if the function gives an int. `byte[]` and `tiny[]` give `number[]`, unless another type is wanted.
  - Matrices only have `map`, whose function also gets every index.
  - The functions are not values: a variable or a ritual of yours cannot take one.
- **Pipelines:** `|>` gives a value to a ritual as its first argument, so that steps read in the order they happen:

  ```ts
  "3,4,5" |> split(",") |> map(Number) |> sum |> add(30) |> tell; // tell(add(sum("3,4,5".split(",").map(Number)), 30))
  immortal area = radius |> (r => r * r * Math.PI);               // a function, with one parameter
  immortal gold = "oak" |> open salvage "nothing" |> shout;       // shouts the gold, or else "nothing"
  ```

  - After `|>` comes the name of a ritual or built-in function, with its other arguments if it has any, or a function.
    `map`, `filter`, `reduce`, `some`, `every`, `findIndex`, `sort`, `split` and `substring` work too, unless you have a ritual with that name.
  - It is only another way to write a call, and costs nothing. A flow stays one loop.
  - Everything else binds tighter: `1 + 2 |> double` is 6. To go on with the result, use parentheses: `(x |> double) + 1`.
    After a `? :`, it belongs to the last part, unless that is in parentheses.
- **Sorting:** `list.sort()` for numbers and words, or `people.sort(p => p.age)` with what to sort by; `-p.age` turns it around. It gives a new
  list, and what is equal stays in the same order. `list.slice(from, to)` gives a part of any list, `list.indexOf(x)` a place or -1, and `list.includes(x)` whether it is there.
- **Tomes** are dictionaries, from words or numbers to anything:

  ```ts
  mortal ages: tome<words, number> = { "Ada": 36 };
  ages["Alan"] = 41;
  ages["Ada"] += 1;
  ages["Eve"] = ages.get("Eve", 0) + 1;                 // 0 if there is none
  ask (ages.has("Alan")) ages.drop("Alan");
  chant (immortal name, age := ages) tell(name, age);   // also ages.length, ages.keys() and ages.values()
  ```

  - Asking for an entry that is not there is a doom, as it is for arrays; `get` and `has` are not.
  - The entries are in the order in which they came, until you drop one: then the last one takes its place.
  - A tome cannot go to JavaScript or become JSON, TOML or CSV yet. `tell` prints it.
- **Runes:** a ritual in WebAssembly, for what the language has no word for:

  ```ts
  runes ones(x: int): int { local.get x  i32.popcnt }   // counts the bits that are 1
  ```

  - Parameters and the result are `number` (`f64` inside), `float` (`f32`), `int` and `thuth` (`i32`) or `float4` (`v128`). `local h i64` makes a
    variable. Comments work as elsewhere, and line breaks mean nothing.
  - They only calculate: there are no instructions for memory, jumps, calls or the divisions that can end a program. So a mistake in them
    gives a wrong number at worst. The compiler checks what every instruction takes.
  - Gradients cannot go through them, and they cannot run on the graphics card.
- **Rituals for any type:** in `ritual first<T>(list: T[]): T { give list[0]; }`, `T` is whatever type the ritual is called with. It is compiled
  again for each one, so it is as fast as others, and errors in it only show up once it is used. JavaScript does not see it, and it cannot be enchanted yet.
- **Glyphs:** a fixed set of named values, and a type of its own:

  ```ts
  glyph Phase { Dawn, Dusk, Night }

  mortal now = Phase.Night;
  ask (now === Phase.Night) console.log(`it is ${now}`); // it is Night
  ```

  They can only be compared with `===` and `!==`, turn into their name as text, and are plain strings on the
  JavaScript side: `Phase` becomes `"Dawn" | "Dusk" | "Night"`.
- **Archetypes:** structures with a fixed set of typed fields. A field without a type is a `number`:

  ```ts
  archetype Candle { x, y, color: words, lit: thuth }

  immortal y = 20;
  immortal c = evoke Candle { x: 10, y, color: "red", lit: no }; // "y" is short for "y: y"
  c.lit = yes;
  console.log(c); // Candle { x: 10, y: 20, color: "red", lit: true }
  ```

  Every field needs a value. As with JavaScript objects, variables share an archetype instead of copying it, `===` asks
  whether two are the same one, and `immortal` protects the variable but not the fields. There is no `null`, so
  an archetype that refers to its own kind does so through an array: `archetype Tree { name: words, kids: Tree[] }`.
  On the JavaScript side they are plain objects, copied on the way in and out.
- **Copies:** `b = a` gives the same archetype, list, tome or matrix another name, so a change of one is a change of both.
  `mirror(a)` makes a full copy, with everything in it:

  ```js
  immortal list = [ada, bob];
  immortal same = list;         // same.push(eve) also changes list
  immortal own = mirror(list);  // own[0].age++ changes neither list nor ada
  ```

  What was the same inside is the same in the copy, so archetypes that contain themselves work too. `list.slice(0, list.length)`
  copies only the list. Numbers, words, `thuth` and glyphs never change in place, so they need no copy. For a gradient, only
  a `mirror` of vectors and matrices can be followed.
- **Spirits** are one of several archetypes:

  ```ts
  archetype Circle { x, y, r }
  archetype Box { x, y, width, height }
  spirit Shape { Circle, Box }

  ritual area(s: Shape): number {
    divine (s) {
      Circle c => give Math.PI * c.r ** 2;
      Box b => give b.width * b.height;
    }
  }
  ```

  - `divine` looks at what something is. It has to cover everything, or have an `else =>`. After `=>` comes a statement or a block, and several
    cases can share one: `Circle, Box => { }`. It also works for runes, numbers and words: `divine (op) { "+", "-" => … else => … }`.
  - A file does not have to summon the archetypes of a spirit to ask for them.
  - `s is Circle` asks the same. In `ask (s is Circle) { … }`, `s` is a `Circle` then.
  - `s.x` works right away, because all of them have an `x` of the same type at the same place.
- **Void** means that there is nothing. Only a type with a `?` allows it, so a program cannot forget to check:

  ```ts
  ritual find(people: Person[], name: words): Person? {
    chant (immortal p of people) ask (p.name === name) give p;
    give void;
  }

  ask (immortal p := find(people, "Ada")) tell(p.age); // only if there is one
  tell(nickname ?? "nobody");                          // or something else instead
  ask (p === void) give;                               // after that, p is a Person
  ```

  - What a check finds out only counts for immortals, and for local mortals and parameters that never change. For others, use `ask (immortal x := …)`.
  - Words, arrays, archetypes, spirits and tomes can be void; numbers, `thuth` and glyphs cannot.
  - Spirits and values that may be void cannot go to JavaScript or Go, or become JSON, TOML or CSV yet. `tell` prints them.
- **Doom:** `doom "too late"` is for mistakes in the program. It stops everything with that message, from anywhere.
  There is no way to catch it in ritual; JavaScript gets an `Error` named `Doom`.
- **Falter** is for failures that can be expected. A ritual says what it falters with, and its callers must react:

  ```ts
  glyph Trouble { Empty, Cursed }

  ritual open(chest: words): words falters Trouble {
    bury console.log("the lid closes");       // runs when this block ends, however it ends
    ask (chest === "") falter Trouble.Empty;
    give "gold";
  }

  immortal a = open("") salvage "nothing";    // another value instead
  immortal b = open("") salvage (why) {       // or a block, which has to leave
    doom `no treasure: ${why}`;
  };
  ritual loot(): words falters Trouble { give open("oak") + open("iron"); } // or pass it on
  ```

  - The compiler rejects a call that may falter if it is neither salvaged nor passed on. `falters` takes any type.
  - `bury` belongs to the block around it. Several of them run in reverse order. It does not run on `doom`.
  - JavaScript gets an `Error` named `Falter`, with the value in `reason`. The other way round, what a function
    declared as `summon ritual f() falters words` throws becomes a falter with its message.
- **Waiting:** `slumber(ms)` waits, and so does a `summon distant ritual`, which is a JavaScript function that may
  return a promise. A ritual that calls one of them waits too, without any extra words. JavaScript gets a `Promise` from it.

  ```ts
  summon distant ritual whisper(to: words): words falters words from "./spirits.js";

  reveal ritual greet(): words {
    slumber(500);
    give whisper("Morgana") salvage "silence";
  }
  ```

  Other rituals and curses may run in the meantime. Curses and `bury` cannot wait themselves.
- **Timers keep time**, even while another ritual calculates:

  ```ts
  mortal done = 0;

  ritual status() {
    chant (done < 100) { tell(done, "%"); slumber(200); }
  }

  coven {
    status();
    { chant (done < 100) { hardWork(); done++; } }   // never waits, but status still reports
  }
  ```

  - A program runs one thing at a time. When a `chant` or a ritual that calls itself has kept it busy for 10 ms, those whose
    slumber is over run right there, until they end or wait again. Then the calculation continues.
  - So a top-level variable, and what is in an archetype or an array, may change in the middle of a `chant`. A ritual that never waits and
    has neither a `chant` nor calls itself is not interrupted.
  - Only slumbers do this. The answer of a `distant` ritual, a click or a new call from outside arrives when the calculation
    waits or ends, and two long calculations run one after the other. A page in a browser does not repaint meanwhile either.
  - A clash or `@timeout` cannot stop an arm in the middle of a calculation that others have cut into, only as soon as it waits; a
    `@timeout` around the calculation itself stops it on time.
- **Coven** and **clash** run several things at once:

  ```ts
  coven {                                        // waits for all of them
    immortal sun = whisper("Sol");
    immortal moon = whisper("Luna");
    { slumber(100); console.log("still waiting"); }
  }
  immortal all = coven (immortal n of names) whisper(n);     // an array of the results
  immortal few = coven 2 (immortal n of names) whisper(n);   // at most two at a time
  immortal first = clash { whisper("Sol"); whisper("Luna"); } // the first that succeeds
  ```

  - When one arm of a coven falters, so does the coven. A clash falters only if all of its arms do.
  - The arms that are not needed anymore are stopped where they wait, and run what they have buried. JavaScript that they were
    waiting for is not interrupted; its answer is ignored.
  - An arm can also be a block, with `give` for its result. It works with copies of the variables around it and cannot change
    those, but it can change top-level ones.
- **Enchantments** wrap a ritual, and **wards** guard one:

  ```ts
  enchantment logged(label: words) {
    console.log(`${label} begins`);
    immortal result = unleash(); // runs the ritual with its original values
    console.log(`${label} gave ${result}`);
    give result;
  }

  ward notNegative(n) {
    ask (n < 0) doom `${n} is negative`;
  }

  @logged("root")
  @notNegative
  reveal ritual root(n) { give Math.sqrt(n); }
  ```

  The one written on top runs first. Calls from inside the ritual itself go through them too. They also work on
  `summon`ed rituals.

  - An enchantment may change the result, skip `unleash()` or repeat it. It is compiled separately for each ritual,
    so the same one fits any result type. This also means that type errors in it only show up once it is used. In a ritual
    that gives nothing, `give unleash()` is fine but `immortal result = unleash()` is not. Its values must be
    fixed ones: a number, words, `yes`, `no`, a value of a glyph or an `immortal`.
  - A ward sees the parameters of the ritual that have the same names as its own, and the types must match.
- **On archetypes,** both run once for every `evoke`, and a ward also whenever a field gets another value:

  ```ts
  mortal born = 0;

  enchantment numbered {
    immortal it = unleash(); // the new one, with the values of the evoke
    it.id = ++born;
    give it;
  }

  ward alive(hp, max) {
    ask (hp < 0 || hp > max) doom `${hp} is not between 0 and ${max}`;
  }

  @numbered
  @alive
  archetype Hero { id, hp, max, name: words }

  immortal ada = evoke Hero { id: 0, hp: 5, max: 10, name: "Ada" };
  ada.hp -= 9; // Doom: -4 is not between 0 and 10
  ```

  - The names of a ward say which fields it is for: `alive` runs for `hp` and `max`, but not for `name`. It sees the new value before that
    is stored, and the other fields as they are. A ward without names runs for every field.
  - `=`, `+=`, `++` and a change of one part, as in `hero.at.x = 1`, all count, also through a spirit. A change
    inside of a list, such as `hero.items.push(x)`, does not. `hero.weights *= 2` changes a vector in place, so there the ward comes after it.
  - `mirror`, `reveal(json, …)` and JavaScript make archetypes without `evoke`, so neither runs.
  - On `evoke`, a ward runs once and sees the values that were given, before there is a new one.
  - If a ward falters, so do the assignment and the `evoke`. All wards of an archetype have to falter with the same type.
    An enchantment can only falter if a ward does, and otherwise use `doom`.
  - It is all worked out when compiling: archetypes without any of this, and changes of fields that no ward names, are as fast as before.
- **`@relic`** marks a ritual that should not be used anymore: `@relic("use greetAll()") ritual greet() { }`, or just `@relic`. It still
  works, but the compiler warns wherever it is used, except in other relics. In the typings it is `@deprecated`.
- **Ready-made enchantments,** which a program can replace with its own:

  | | |
  | --- | --- |
  | `@retry(3)`, `@retry(3, 100)` | up to 3 attempts while it falters; waits 100 ms, then 200 ms, and so on |
  | `@timeout(500)`, `@timeout(500, Trouble.Slow)` | stops it after 500 ms and falters, with words or the given value |
  | `@repeat(3)`, `@repeat(3, 100)` | runs it 3 times, with a pause of 100 ms |

  `@timeout` also stops a ritual that is stuck in a loop or in endless recursion, and what it has buried still runs. For
  that, the rituals that it may call look at the clock now and then; all others are compiled without it. It
  cannot interrupt a JavaScript function, a curse or a `bury`. What the ritual had already changed stays changed.
- **Curses** lie in wait until their condition comes true:

  ```ts
  mortal souls = 0;

  curse (souls > 13) {
    console.log(`a spirit is summoned by ${souls} souls`);
  }

  reveal ritual offer(n) { souls += n; }
  ```

  - A curse strikes when the condition turns from `no` to `yes`, or at once if it already holds when the program reaches
    the curse. It strikes again only after the condition has been `no` in between. `banish` lifts it for good.
  - The condition may read top-level `mortal`s, fields of archetypes and arrays, directly or through rituals that it calls, so
    `ritual danger() { give souls * 2; }` works as a derived value. It must not change anything or ask JavaScript.
  - The compiler traces what the condition reads and adds a check right after each write that may matter; there
    are no subscriptions and no polling. Archetypes and arrays can be shared, so they are traced by type: a condition that reads
    `ball.x` is checked after a change to `x` of any `Ball`.
  - The check happens in the middle of a ritual, so a curse can see one variable updated and the next one not yet.
  - A curse may set off others, but not itself while it runs.
- **Vectors and matrices:**

  ```ts
  immortal x: matrix = [[1, 2], [3, 4], [5, 6]];     // 3 rows, 2 columns
  mortal w = float[2, 16];                            // zeros; also float[8] and float[2, 3, 4]
  w[0, 1] = 0.5;

  immortal hidden = tanh(x @ w + 1);                  // "@" multiplies matrices, the rest goes number by number
  w -= transpose(x) @ hidden * 0.01;                  // changes w in place
  tell(w.rows, w.columns, hidden.row(0), sum(hidden));
  ```

  - Smaller numbers take less memory in an array: `int` and `float` 4 bytes, `half` 2 (about 3 digits, up to 65504), `byte` 1 (0 to 255)
    and `tiny` 1 (-128 to 127), instead of 8. What you store in one is
    rounded; an `int`, `byte` or `tiny` starts over at the end.
  - `float[]` is a vector, `float[,]` a matrix and `float[,,]` a cube. The words `vector`, `matrix` and `cube` mean the
    same. Up to 8 directions work, such as `float[,,,]`, and `half`, `int`, `byte` and `tiny` as well. A matrix is one block of memory, so all rows are equally long and cannot grow;
    `float[][]` is an array of separate rows, and `matrix(rows)` makes one block of it.
  - `@` multiplies matrices and vectors; for two vectors it gives a number. It has to be on the same line as its left side.
    With more than two directions, it multiplies the matrices in the last two.
  - `+ - * /` go number by number. Where one side has the size 1, or no such direction, it is repeated: a matrix and a vector
    work row by row, and `m - mean(m, 1).reshape(m.rows, 1)` takes its mean from each row. Shapes that do not fit are a
    doom: `cannot multiply 32×784 by 128×10`.
  - `< > <= >=` and `equal(a, b)` give 1 where it holds and 0 elsewhere, for `where(mask, a, b)`. `x ** n` takes a number as `n`.
  - Number by number: `exp log sqrt abs sin cos erf floor round`, `clamp(x, low, high)`, `smoothstep(low, high, x)`. The last two also take a plain number.
  - For neural networks: `relu`, `leakyRelu(x, 0.01)`, `elu`, `gelu`, `silu`, `softplus`, `sigmoid`, `tanh`, `dropout(x, rate, seed)`,
    `softmax` and `logSoftmax` for every row, and `crossEntropy(scores, labels)`, with the number of the right column for each row.
  - To one number: `sum`, `mean`, `max`, `min`. `sum(m, 0)` goes along direction 0, so it gives the sum of every column; -1 is the
    last direction. `argmax` gives the place of the largest, for a matrix one for every row.
  - `cumsum(x)` adds up along the last direction, so each number becomes the sum of all up to it; `cumsum(m, 0)` goes along another one.
    `topK(v, 5)` gives the places of the 5 largest numbers, the largest first; `take(v, places)` has the numbers.
  - `einsum("bij,bjk->bik", a, b)` has a letter for every direction. Equal letters are multiplied, and those that are not behind
    the arrow are added up. It is written out while compiling, as `permute`, `reshape`, `@` and so on.
  - For pictures: `convolve(x, w, stride, padding)` goes over `x[picture, channel, y, x]` with filters `w[filter, channel, y, x]`; without the
    first direction of `x`, it is one picture. `pool(x, 2)` takes the largest number of every square of 2 × 2, and `poolMean(x, 2)` the average.
  - `uniform(seed, 2, 3)` has random numbers from 0 to 1 and `normal(seed, 2, 3)` normally distributed ones, the same for a
    seed on every computer.
  - Moving: `transpose(m)`, `permute(c, 2, 0, 1)`, `join(a, b, direction)`, `take(m, [3, 0])` for some rows, `m.row(i)`,
    `slice(from, to)`, `reshape(…)`, `copy()`, `fill(x)`, `shape`, `rows`, `columns`, `length`.
  - `floats(a)`, `halves(a)`, `ints(a)`, `bytes(a)`, `tinies(a)` and `numbers(a)` convert. Operators turn small numbers into floats by
    themselves, but not a `number[]`.
  - Hex is a way to write numbers: `0xFF`. `toHex(bytes)` makes words of a `byte[]`, and `fromHex(words)` falters if it cannot.
  - These run on vector instructions, 4 floats at a time, and give the same bits in every browser and in Go. Big multiplications can use several
    cores: see [Ritual and JavaScript](javascript.md) and [Realm](realm.md#realm). Nothing in the source changes for that.
- **Small vectors**, for graphics and simulations:

  ```ts
  archetype Particle { place: float3, speed: float3 }

  immortal p = evoke Particle { place: [0, 10, 0], speed: float3(1, 0, 0) };
  p.speed.y -= 9.81 * dt;
  p.place += p.speed * dt;                            // goes lane by lane

  immortal view = lookAt(float3(0, 2, 8), p.place, float3(0, 1, 0));
  immortal seen = perspective(1, 16 / 9, 0.1, 100) @ view @ float4(p.place, 1);
  tell(seen.xy / seen.w, length(p.speed), p.speed.zyx);
  ```

  - `float2`, `float3` and `float4` are values, like numbers: `=` copies them, and they sit right inside an archetype or array, without
    memory of their own. A wrong size is an error while compiling, not a doom.
  - `float3(1, 2, 3)`, `float3(0)` for the same everywhere, and `float4(v, 1)` from parts. Where one is wanted, `[1, 2, 3]` works as well.
  - The names are `x y z w`, or `r g b a`. Several at once give a new vector, such as `v.xz` or `v.bgr`; you can change one at a time.
  - `+ - * /` go lane by lane, also with a number. `a @ b` is the dot product, and `===` compares all lanes.
  - `float4x4` is a matrix with 4 rows and 4 columns, and a value too. `m @ v` and `m @ m` multiply, `transpose(m)` turns it,
    `m[row, column]` and `m.row(i)` read it, `m.copy()` makes a `matrix` of it and `float4x4(matrix)` the reverse. Its numbers go row by row; WebGPU
    and WebGL want columns, so give them `transpose(m)`.
  - `abs sqrt floor round` work on every lane, `min(v, w)`, `max(v, 0)` and `clamp(v, low, high)` take vectors or numbers, and `max(v)` is the largest number.
  - Ready-made: `dot length distance normalize cross mix reflect`, and `translation scaling rotation lookAt perspective`. `inverse(m)` undoes a
    `float4x4`, for example to find what is under the mouse; it dooms if there is none.
  - Gradients go through them, so the parts of a simulation can learn: a `float3` or a `float4x4` in an archetype changes like a `float`.
  - `list.fill(v)` sets all of a list, and `matrix(places)` makes a table of a `float3[]`, which JavaScript gets as one `Float32Array`. In safetensors, a
    `float3` has the shape `[3]`, a `float3[]` `[n, 3]` and a `float4x4` `[4, 4]`.
  - Moving a million particles by their speed takes about 4 ms, and about 20 ms with a `float[]` for each place and speed.
- **Learning:**

  ```ts
  archetype Net { w: matrix, b: vector }
  ritual loss(net: Net, x: matrix, labels: number[]): float { give crossEntropy(x @ net.w + net.b, labels); }

  immortal net = evoke Net { w: normal(1, 784, 10) * 0.01, b: float[10] };
  immortal first = zeros(net);                        // what Adam remembers
  immortal second = zeros(net);
  chant (mortal step = 1; step <= 1000; step++) {
    mortal error = 0;
    immortal g = gradient(error = loss(net, x, labels));  // a Net that tells how each number changes the loss
    adam(net, g, first, second, step, 0.001);
  }
  ```

  - `gradient(f(net, …))` runs a ritual of yours that gives a number, and works out how the result changes with every float in
    the first argument. It has the same type as that argument: an archetype, a matrix, an array of archetypes, or one number. A field
    with a `number` or a `half` is a setting, and stays as it is.
  - The ritual may use chants, asks, recursion and other rituals. It cannot wait or falter. Inside it, make new matrices rather
    than change those that were used: `x = x + y`, not `x += y`. Single elements of a `float[]`, a matrix or a list of small vectors can take numbers that
    learn, as in `out[i] = x * w`. What a gradient cannot follow is an error or a doom, never a wrong result.
  - `descend(net, g, rate)` takes a simple step. `adam(net, g, first, second, step, rate)` learns faster; after the rate may
    come how fast it forgets (0.9, 0.999), a tiny number against division by zero (1e-8) and the decay of weights (0).
  - To write your own optimizer, `transmute(net, g, (w, g) => w - rate * g)` applies a formula to every float of a net, with those at the same place in others like it.
    `condense(g, (sum, x) => sum + x * x, 0)` makes one number of all of them. This is all of momentum, for any net:

    ```ts
    ritual momentum<T>(net: T, g: T, speed: T, rate) {
      transmute(speed, g, (v, g) => v * 0.9 + g);
      transmute(net, speed, (w, v) => w - rate * v);
    }
    ```

    A formula works number by number. Adam written like this takes about 20 ms for a million weights, and the built-in one about 1 ms.
  - `pack(m, 4)` makes a matrix with 4 bits for every number, or 8. It needs a sixth or a third of the memory (32 numbers of a column share a
    scale), and its type is `packed`. `x @ p` and `take(p, rows)` work as before, `unpack(p)` makes a matrix again, and safetensors can save
    it. One row at a time is even faster than with the matrix. What is inside cannot be changed or learn, but what comes before it can:

    ```ts
    archetype Light { up: packed, down: packed }
    ritual think<B>(x: matrix, b: B): matrix { give relu(x @ b.up) @ b.down; } // for a Light, or for one with matrices
    immortal light = evoke Light { up: pack(net.up, 4), down: pack(net.down, 4) };
    ```
  - A gradient keeps everything that was calculated until it has gone back over it. `recall(layer(net, x))` keeps only what goes into the
    ritual, and calls it again on the way back. That takes about a third longer at most, and much less memory: 24 layers for 2048 rows need 190 MB
    instead of 630 MB. The ritual has to give a vector or matrix, and do the same both times. Outside of a gradient it is an ordinary call.
  - `clip(g, 1)` makes a gradient smaller if it is longer than 1 as one long vector, and gives its length.
  - For transformers, with matrices of 2 or more directions:
    - `attention(q, k, v)` gives each row of `q` a mix of the rows of `v`, by how well it fits those of `k`. A fourth argument is a mask
      with 0 where it must not look; `past(n)` is the one that hides what comes later.
    - `layerNorm(x)` gives every row the mean 0 and the variance 1, and `rmsNorm(x)` only the mean square 1. To learn a scale: `layerNorm(x) * scale + shift`.
    - `rotate(x, start)` turns each row by its place, so that attention knows how far apart two are. The first half of the columns goes with the
      second half, as in the weights of Llama on Hugging Face.
  - These, `clip` and what is behind tomes and `sort` are written in Ritual, in `compiler/ready.rit`. To change one, copy it into your program: a ritual of yours with
    the same name goes first.
  - `examples/gpt` is a small language model with its own tokenizer, which learns a tale in a few seconds: `ritual run examples/gpt/learn.rit`. The network itself is in `gpt.rit`.
  - `examples/mnist` learns the real MNIST digits in under 3 minutes and gets 99.2% of the test pictures right.
    It is made of several files and runs both in Node and with `ritual run`. `ritual serve examples/mnist` has a page where you draw a digit and the model reads it.
  - `examples/liquid` moves thousands of drops of a liquid in a glass box, with small vectors: `ritual build examples/liquid/liquid.rit`, then
    `ritual serve examples/liquid`. 6,000 drops take about 12 ms for each picture, on one core. Drag to stir it.
  - `examples/suspension` has four materials of different weight and texture that push each other around without mixing: `ritual build
    examples/suspension/suspension.rit`, then `ritual serve examples/suspension`. Each cell is a `float4`, and the flow comes from multiplying matrices.
  - `examples/galaxy` lets two galaxies meet, on the graphics card, which also draws them: see [Chants of your own](graphics.md#chants-of-your-own) and [Pictures](graphics.md#pictures).
  - `examples/candles` is a small world of triangles in which you walk with W A S D, look around with the mouse and light candles, with shadows from rays:
    `ritual build examples/candles/candles.rit -gpu auto`, then `ritual serve examples/candles`. Its `page.js` is made to be copied: it gives a program the keys
    and the mouse, see [Mouse and keyboard](graphics.md#mouse-and-keyboard).
  - `examples/digits.rit` learns to read digits in a few seconds; `examples/neurons.rit` works out its gradients by hand.
- `examples/grimoire` is a SQL database of nearly 12,000 lines, with a page to try it out: `ritual realm examples/grimoire/realm.json`, then
  http://localhost:8095/grimoire/. Its [README](../examples/grimoire/README.md) says what it understands and how it works.
- `examples/hearthwood` is a game of more than 12,000 lines: a world to explore, crafting, building, 28 quests, sounds and music, all of it made by code.
  `ritual build examples/hearthwood/hearthwood.rit` and `ritual build examples/hearthwood/sounds.rit`, then `ritual serve examples/hearthwood`. See its
  [README](../examples/hearthwood/README.md).
- **Sigils** give a meaning to operators:

  ```ts
  archetype Vec { x, y }
  sigil +(a: Vec, b: Vec): Vec { give evoke Vec { x: a.x + b.x, y: a.y + b.y }; }
  sigil *(a: Vec, k: number): Vec { give evoke Vec { x: a.x * k, y: a.y * k }; }
  sigil -(a: Vec): Vec { give a * -1; }

  mortal p = start + speed * 0.5;
  p += wind;
  ```

  - They are `+ - * / % @ < <= >= <> #` with two values, and `-` and `#` with one. `<>` and `#` have no meaning of their own, so they are
    yours to define: `sigil <>(a: Vec, b: Vec): thuth { give a.x === b.x && a.y === b.y; }`. `+=` and the like follow from their operator, and `a > b` is `b < a`.
  - The compiler picks the sigil by the types, which have to match exactly: `Vec * number` does not allow `number * Vec`.
  - At least one side is an archetype, and the sigil is in the same file as that. Whoever summons the archetype, or just gets one, can use it.
  - `<>` and `#` may also be for basic types alone: `sigil #(s: words): number { give s.length; }`. Such a sigil works in the whole program,
    so there can only be one for the same types.
  - `===` still asks whether both are the same archetype, and `+` with words still joins them.
  - A sigil can do what a ritual can: wait, falter, be enchanted, and be followed by a gradient. JavaScript does not see it.
- **Artifacts** are files as values, with `name`, `type` (the media type) and `bytes`:

  ```ts
  reveal ritual shout(a: artifact): artifact {
    a.bytes.push(33);
    give evoke artifact { name: "loud-" + a.name, type: a.type, bytes: a.bytes };
  }
  ```

  - In JavaScript they are `File`s: `await shout(input.files[0])`. Reading a `File` takes time, so a revealed ritual that takes artifacts,
    also inside an archetype or array, always gives a `Promise`. A `Blob` or `{ name, type, bytes }` works as well.
  - A summoned ritual that gives a `File` has to be `distant`, for the same reason. Otherwise it can give `{ name, type, bytes }`.
  - `type` may be left out if it is not known; then it is `""`. `tell(a)` prints `cat.png (image/png, 1234 bytes)`.
  - Files on disk and services: see [Files and services](realm.md). In Go they are `host.Artifact`.
- **Formats:** `imprint(json, value)` writes a value and `reveal(json, text)` reads one. The others are `toml`, `csv` and `safetensors`. These
  words only mean a format there, so variables may have the same names. In a pipeline the value goes in front:
  `gift |> imprint(json)`.
- **Safetensors:** `imprint(safetensors, net)` makes a `byte[]` of an archetype in the file format that PyTorch and others use, and
  `immortal net: Net = reveal(safetensors, file) salvage …` reads one. The names are the path to a matrix, such as
  `layers.0.weight`. What the archetype does not mention is ignored; 16-bit floats and whole numbers are converted to what the field says.
- **Operators:** all the arithmetic, bitwise, comparison, logical, ternary and assignment ones, `++`/`--`, and
  template strings. `==` means `===`.
- **Built-ins:** `tell`, `console.log`, `String(x)`, `Number(words)`, `isNaN(x)`, most of `Math`, `.length`, `push`, `pop`, `charCodeAt`, `indexOf`, `includes`, `startsWith`, `endsWith`,
  `substring`, `split`, `join` for words[], `String.fromCharCode`, `toUtf8` and `fromUtf8`, `imprint` and `reveal`.
- **JSON:** `reveal` gives the type that the place asks for, and falters with words if the text does not fit it:
  `immortal gift: Gift = reveal(json, text) salvage (why) { … };` where `why` is for example `offerings[0]: 'weight' is missing`.
  Every field of the archetype must be there and none may be `null`; others are ignored. Glyphs are written as their names.
- **`tell(x)`** prints. An archetype is printed as TOML, everything else as `console.log` does. A ritual of your own with that name
  takes its place.
- **Archetypes in words:** `${value}`, `String(value)` and `"" + value` give the name of the archetype, and then its fields like TOML:

  ```
  Candle
  color = "red"
  height = 5
  ```

  This also works for what TOML cannot hold: `void`, tomes, spirits (`[shape] # Circle`), and archetypes that contain themselves
  (`{ ... }`). The name alone is the first line: `` `${value}`.split("\n")[0] ``. In a list, and in
  `console.log`, an archetype stays on one line: `Candle { color: "red", height: 5 }`.
- **TOML:** works the same for archetypes: `immortal c: Config = reveal(toml, text) salvage …`. Reads TOML 1.0 and 1.1. Dates and times
  become `words`, just as they are written. Mistakes come with the line: `line 3: 'port' is there twice`.
- **CSV:** archetypes with a header (`Row[]`), or plain rows (`words[][]`, `number[][]`). Columns are found by name, in any order; more
  are ignored. The fields must be `number`, `words`, `thuth` or glyphs. Another separator comes last:
  `reveal(csv, text, ";")`, or `"\t"`, `"|"`, `":"`. Mistakes come with line and column: `line 2, weight: expected number`.
- The JavaScript for TOML and CSV is only part of the module if the program uses them.
- **Several files:** `reveal` lets other files use a ritual, archetype, glyph, enchantment, ward or top-level variable, and `summon` gets them:

  ```ts
  // net.rit
  reveal archetype Net { w: matrix }
  reveal ritual create(): Net { give evoke Net { w: normal(1, 784, 10) }; }
  ritual helper() { }                                  // only for this file

  // main.rit
  summon { Net, create as makeNet } from "./net.rit";
  immortal net = makeNet();
  ```

  - Paths start with `./` or `../` and are relative to the file. A file runs once, before those that summon from it, and two files cannot
    need each other. Several files may use the same name for things that they do not reveal to each other.
  - Everything becomes one program. JavaScript and Go only get the rituals that the main file reveals.
- **Host interop:** `reveal ritual f()` is callable from JS; `summon ritual f(x)` is implemented by JS. See [Ritual and JavaScript](javascript.md).

Not supported: methods, inheritance, closures, functions as values, `null`/`undefined`.

Differences from JS at run time:

- Reading outside an array or string throws a `RangeError` instead of giving `undefined`. `a[a.length] = x` appends.
- Converting a `thuth` to text gives `"true"` or `"false"`, as in JS.
- Memory is freed automatically, but only while no ritual is running: after a call from JavaScript has returned, or while all
  rituals are waiting. Archetypes, arrays and words that nothing can reach anymore go away then. One long calculation keeps
  everything it makes until it ends or waits, and memory that the module once had is reused but not given back to the browser.
- In a program with vectors or matrices, loops free memory as well, at the start of a step: matrices, arrays of numbers and
  words that are not needed anymore. A new archetype that the loop stores outside of itself keeps everything alive that was made until then, so
  change the fields of one archetype in a long loop rather than making a new one in every step.
