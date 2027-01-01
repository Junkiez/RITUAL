<p align="center"><img src="playground/logo.png" width="220" alt="An eye with a text cursor as its pupil, between two thorny, dripping braces"></p>

# ritual

A small compiler that turns a JS-like language with words of its own into WebAssembly. The programs run in browsers, in Node,
and inside Go programs. There are two that make the same bytes: one in Go, and one in Ritual itself.

```ts
archetype Candle { color: words, height }

ritual burn(c: Candle, hours): words falters words {
  ask (hours > c.height) falter `the ${c.color} candle went out`;
  c.height -= hours;
  give `the ${c.color} candle has ${c.height} left`;
}

immortal candle = evoke Candle { color: "red", height: 5 };
chant (immortal hours := [2, 2, 2]) {
  hours |> (h => burn(candle, h) salvage (why) { tell(why); banish; }) |> tell;
}
```

It has static types, vectors and matrices with gradients (a [small GPT](examples/gpt/gpt.rit) takes about 30 lines), reactive
conditions, structured concurrency, and isolated services.

## Start

Ready-made programs for Windows, Linux and macOS, each for x86-64 (`amd64`) and ARM (`arm64`), are under
[Releases](https://github.com/Junkiez/RITUAL/releases). On Linux they need glibc, so Alpine does not run them. macOS refuses programs from the
internet that are not signed: `xattr -d com.apple.quarantine ritual` allows this one. They cannot make native programs, for which you have to build
`ritual` with LLVM, see "Native programs".

To build it yourself, you need [Go](https://go.dev/dl/) 1.25; an older one since 1.21 downloads that by itself. In this folder:

```
go build                                 # makes the program "ritual"
go run . run examples/gpt/learn.rit      # runs a program right here
go run . realm examples/realm/realm.json # isolated services, see "Realm"
go test ./...                            # needs Node.js to execute the compiled modules
```

For the demo in the browser, open http://localhost:8080 after:

```
go run . build examples/demo.rit -o web/app.wasm
go run . serve
```

The page has to be served over HTTP: browsers block `fetch` and modules on `file://`.

### Playground

A page where you write Ritual and run it. The compiler in it is a Ritual program itself (`self/compiler.rit`), so there is no server behind
it: these files work on any web server, GitHub Pages included.

```
go run ./playground/build
go run . serve playground
```

"Compile the compiler" lets it compile its own source, which gives the same bytes as the file that is running.

A program may have several files: "+" adds one, which others summon from as in `summon { phaseOn } from "./phases.rit";`. The page offers the
programs no functions from JavaScript and does not use the graphics card. Several cores work if the server isolates the page, as
`ritual serve` does.

"Export" saves the program: `.wasm` is only the binary, and `.zip` has the same three files that `ritual build` writes, with the JavaScript
module and its typings. Functions from JavaScript and the graphics card work there. If the program summons from your own `.js` files, put
them next to it.

### MNIST

`examples/mnist` has a page where you draw a digit and a small network reads it. Its weights are in the repository:

```
go run . build examples/mnist/draw.rit
go run . serve examples/mnist
```

To train or test it, put these four files into `examples/mnist/data` first (11 MB):
[train images](https://ossci-datasets.s3.amazonaws.com/mnist/train-images-idx3-ubyte.gz),
[train labels](https://ossci-datasets.s3.amazonaws.com/mnist/train-labels-idx1-ubyte.gz),
[test images](https://ossci-datasets.s3.amazonaws.com/mnist/t10k-images-idx3-ubyte.gz),
[test labels](https://ossci-datasets.s3.amazonaws.com/mnist/t10k-labels-idx1-ubyte.gz).

## Language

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
    cores: see "JavaScript module" and "Realm". Nothing in the source changes for that.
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
  - `examples/galaxy` lets two galaxies meet, on the graphics card, which also draws them: see [Chants of your own](#chants-of-your-own) and [Pictures](#pictures).
  - `examples/candles` is a small world of triangles in which you walk with W A S D, look around with the mouse and light candles, with shadows from rays:
    `ritual build examples/candles/candles.rit -gpu auto`, then `ritual serve examples/candles`. Its `page.js` is made to be copied: it gives a program the keys
    and the mouse, see [Mouse and keyboard](#mouse-and-keyboard).
  - `examples/digits.rit` learns to read digits in a few seconds; `examples/neurons.rit` works out its gradients by hand.
- `examples/grimoire` is a SQL database of nearly 12,000 lines, with a page to try it out: `ritual realm examples/grimoire/realm.json`, then
  http://localhost:8095/grimoire/. Its [README](examples/grimoire/README.md) says what it understands and how it works.
- `examples/hearthwood` is a game of more than 12,000 lines: a world to explore, crafting, building, 28 quests, sounds and music, all of it made by code.
  `ritual build examples/hearthwood/hearthwood.rit` and `ritual build examples/hearthwood/sounds.rit`, then `ritual serve examples/hearthwood`. See its
  [README](examples/hearthwood/README.md).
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
  - Files on disk and services: see "Files" and "Realm". In Go they are `host.Artifact`.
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
  are ignored. The fields must be `number`, `words`, `thuth` or runes. Another separator comes last:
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
- **Host interop:** `reveal ritual f()` is callable from JS; `summon ritual f(x)` is implemented by JS. See below.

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

## JavaScript module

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

They can also run on the [graphics card](#graphics-card).

Module paths are used as written, so relative ones are relative to the generated file. It uses top-level `await`,
which all current browsers and Node support. `build` refuses to replace a `.js` or `.d.ts` file it did not generate.

## Graphics card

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

### Chants of your own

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
(`ritual build examples/galaxy/galaxy.rit`, then `ritual serve examples/galaxy`). Milliseconds for a step in the browser, on the laptop from above:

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

#### Learning through chants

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

#### Neighbours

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

### Pictures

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

#### Triangles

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

#### Rays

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

#### How fast

Milliseconds in the browser for a picture of 1280 × 720 pixels: clearing it, dots that are 5 pixels wide, and showing it.

| dots | one core | graphics card |
|---|---|---|
| 8,000 | 12 | 8 |
| 100,000 | 47 | 13 |
| 500,000 | 195 | 28 |

`examples/galaxy` draws its stars like that.

### Mouse and keyboard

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

## Go

Package `host` runs a compiled program inside a Go program. It does what the generated JavaScript does elsewhere, on top of
[wazero](https://github.com/tetratelabs/wazero), which needs no C compiler. The only other dependencies are for the [graphics card](#graphics-card), and it needs Go 1.25.

```go
wasm, err := compiler.Compile(source)
program, err := host.Load(ctx, wasm, host.Options{Funcs: map[string]any{ // runs the top-level code, too
	"tell":  func(line string) { fmt.Println(line) },                    // summon ritual tell(line: words)
	"fetch": func(ctx context.Context, url string) (string, error) { … }, // summon distant ritual fetch(…) falters words
}})
defer program.Close()

result, err := program.Call(ctx, "fib", 20) // 6765.0
```

- **Values:** numbers are `float64`, words and glyphs `string`, arrays `[]any` and archetypes `map[string]any`. Parameters of your
  functions, and arguments, can also have more precise types: `int`, `[]string`, or a struct for an archetype. `host.Convert`
  does the same for a result.
- **Matrices:** a `float[]` or `half[]` is a `[]float32`, an `int[]` an `[]int32`, a `byte[]` a `[]byte`, a `tiny[]` an `[]int8`, and a matrix a `*host.Grid` or, if you ask for it, `[][]float32`. A `float3` is a `[]float32` or `[3]float32`, and a `float4x4` a `*host.Grid`.
  `host.Options.Cores` lets several cores work on big multiplications; each needs memory of its own.
- **Errors:** a doom is a `*host.Error`, a falter a `*host.Falter` with its `Reason`. When your function returns an error, a
  summoned ritual falters if it is declared to falter with `words`; otherwise the call fails with that error.
- **Waiting:** `Call` returns when the ritual is done. Several goroutines may call at once; while one ritual waits, others run.
  Functions for `distant` rituals run in a goroutine of their own.
- **Killing:** when the context of a call ends, a ritual that waits is stopped and runs what it has buried. One that is stuck in a
  calculation is killed, which is like a doom: no cleanup, but the program can still be used. (Not if it was made by `ritual build`
  for browsers: then the whole program is lost.) `host.Options.MaxMemory` limits the memory.
- Values that go to Go may be nested 10,000 deep, and no larger than the memory of the program. Beyond that the call fails.
- A function that is called by the program and calls back into it must pass on the context that it got.
- A program of several files is compiled with `compiler.CompileFile(path)`.
- `from "./page.js"` means nothing here; functions are found by name, and `Load` reports those that are missing.

## Native programs

`ritual build tale.rit -native` makes `tale.exe`, or `tale` on Linux and macOS: a small program for the processor itself, which needs neither a browser nor
`ritual`. The compiler makes wasm as always, and [LLVM](https://llvm.org) turns that into machine code. This is an experiment, so `ritual` only has it if you
build it with LLVM 22 and a C compiler. On Windows, with [MSYS2](https://www.msys2.org) and its packages `mingw-w64-ucrt-x86_64-gcc` and
`mingw-w64-ucrt-x86_64-llvm`:

```powershell
$env:PATH = "C:\msys64\ucrt64\bin;$env:PATH"   # also for starting ritual-native
$env:CGO_LDFLAGS = "-lLLVM-22"
go build -tags "llvm22,byollvm" -o ritual-native.exe .
.\ritual-native build examples/liquid/measure.rit -native
.\examples\liquid\measure
```

On Linux and macOS, `go build -tags llvm22` finds LLVM where the usual packages put it. That has not been tried yet.

Five seconds of `examples/liquid` with 6,000 drops, on one core:

| | Seconds |
| --- | --- |
| Native | 1.7 |
| Node | 2.5 |
| `ritual run` | 4.5 |

- All three give the same digits. The exceptions are functions such as `Math.sin`, whose last digit depends on the C library.
- `-cpu x86-64-v3` is for processors with AVX2, and no others can run the result. Without it, any since about 2009 can.
- The whole language works, and memory is freed while a program waits, as elsewhere.
- Large matrices are multiplied by all cores; `tale -cores 1` takes one.
- `behold` opens no window. `tale -picture out.png` keeps the last picture that a program shows.
- `-gpu auto` or `-gpu on` when building lets a program use the graphics card, as described under "Graphics card". It needs the same library when it
  runs: beside the program, in the PATH or in `WGPU_NATIVE_PATH`. Without it, `auto` uses the processor and `on` is an error.
- Rituals that a program summons can be written in C, see below.
- A program that summons `read`, `write`, `erase` or `list` is told its folder when it starts: `tale -files folder`, and `-readonly` if you like. As
  described below, it cannot leave that folder. Pictures work as well, except that JPEGs in CMYK are refused, and that the colors of other JPEGs may be a
  little different from those of `ritual run`.
- A program that looks outside of its memory is stopped, as with wasm.

### Summoning C

```
summon ritual blend(a: float[], by: number): words;
tell(blend([1, 2], 0.5));
```

`ritual build tale.rit -native -header tale.h` writes what such rituals have to look like in C. The same is there as `ritual.h` for the files given with
`-with`, which can be repeated:

```c
#include "ritual.h"
#include <stdio.h>

const char *summoned_blend(ritual_float_list a, double by) { // the program sees what this changes in a list
  for (uint32_t i = 0; i < a.count; i++) a.data[i] *= by;
  char *out = ritual_room(40); // freed after the call
  snprintf(out, 40, "%u numbers", a.count);
  return out;
}
```

```
ritual build tale.rit -native -with blend.c
```

Call `ritual_falter("why")` in a ritual that `falters words`. A `distant` ritual is called the same way, and its result arrives at the
next turn of the program.
C cannot have types with `?`, tomes, archetypes that contain themselves, or falters other than `words`. A missing ritual is an error when building, which
shows what to write.

`go test -tags "llvm22,byollvm" ./native` compares every instruction, values of all kinds, thousands of damaged texts, files and some big programs
with `ritual run`.

## Files

A program sees no files unless you give it a folder:

```
ritual run examples/mnist/check.rit -files examples/mnist/data
```

It may then summon `read`, `write`, `erase` and `list`, described under "Realm". `read` gives `words`, `byte[]` or an `artifact`, whatever the
program declares; the type of an artifact comes from the ending of its name. Paths start at the folder and cannot lead out of it.
With `-readonly` it cannot change anything there. In Go, that is `host.Options{Funcs: realm.FileRituals(files)}`.

## Realm

Package `realm` runs small services that are isolated from each other and from the machine. Each one is a ritual program with its
own memory, virtual files, and a virtual network on which only the services it may call exist. A realm file describes them:

```json
{
  "listen": "localhost:8090",
  "services": {
    "greeter": { "source": "greeter.rit", "public": true, "calls": ["visits", "https://example.com"], "timeoutMs": 2000 },
    "visits": { "source": "visits.rit", "files": "./data", "memoryMB": 16 },
    "guesses": { "source": "guesses.rit", "cores": 4, "accelerator": "auto" }
  }
}
```

`ritual realm realm.json` starts it; public services answer at `http://localhost:8090/greeter/…`. A service reveals a ritual that
answers requests:

```ts
archetype Request { method: words, path: words, body: words, from: words } // also: query, type
archetype Response { status, body: words }                                 // also: type
summon distant ritual send(to: words, r: Request): Response falters words;

reveal ritual serve(r: Request): Response {
  give send("visits", r) salvage (why) { give evoke Response { status: 503, body: why }; };
}
```

Or one for each method: `get`, `post`, `put`, `patch`, `delete`. The query and the body may have types of their own. Go reads them
and refuses a request that does not fit, with the reason, before the service runs (see `examples/realm/scales.rit`):

```ts
archetype Search { name: words, page, tags: words[], exact: thuth }
archetype Find { query: Search }                // GET /?name=Mira&page=2&tags=a&tags=b&exact
archetype Found { status, body: Person[] }      // sent as JSON

archetype Join { body: Person }                 // POST with JSON, TOML, CSV or a form
archetype Problem { status, body: words }

reveal ritual get(r: Find): Found { /* … */ }
reveal ritual post(r: Join): Found falters Problem {
  /* … */
  falter evoke Problem { status: 409, body: "is here already" };
}
```

- **Bytes:** a `body: byte[]` is what was sent or will be sent, whatever its type.
- **Artifacts:** a `body: artifact` is a file. Its name comes from the header `Content-Disposition`, or else from the end of the path. An answer
  gets both headers, so the browser shows or saves it under its name. The type is what the sender says, so check it before you show uploads to others.
- **Forms with files** (`multipart/form-data`): `archetype Form { title: words, cover: artifact, more: artifact[] }` as the body.
- **Query:** `number`, `words`, `thuth`, glyphs and arrays of them. A `thuth` that is not there is `no`, and an array may be empty;
  everything else has to be there, once. Arrays take repeated names, and `ns=1,2` too unless they hold words. More names are ignored.
- **Body:** read by its media type: `application/json` (also if there is none), `application/toml`, `text/csv` for arrays of archetypes,
  `application/x-www-form-urlencoded` like a query. Status 400 means that it does not fit, 415 that this type cannot be read.
- **Answer:** a typed body is written as JSON, or as what the field `type` of the response says. A ritual may also falter with an archetype
  that has a `status`: that is the answer then.
- `send` works the same way in both directions. With a typed body in the response, it falters if the answer does not fit, or has a status
  of 400 or more.
- With `query: words` and `body: words` the service gets the text as it is.

| It may summon | if it was given |
| --- | --- |
| `ritual read(path: words): words falters words`, `write(path: words, text: words)` (or `byte[]`, `artifact` or `vision` in both), `erase(path: words)`, `list(folder: words): words[]` | `files`: `"memory"`, or a folder; `readOnly` |
| `distant ritual send(to: words, r: Request): Response falters words` | `calls`: services, and real servers such as `https://example.com` |

- **Nothing is there by default.** A service that summons something it was not given does not start.
- **Files:** paths cannot lead out of the folder, and links in it are not followed. Files have up to 16 MB, and are read as text unless the program asks for `byte[]`. `"memory"` holds
  64 MB and is gone when the realm closes; a real folder has no total limit.
- **Network:** `from` is the true name of the sender, or empty for the outside. Real servers are matched by scheme, name and port, also
  after a redirect. A request passes at most 16 services.
- **Limits:** 5 seconds for a request, 64 MB of memory and 100 requests at once, unless told otherwise. A service that is stuck,
  doomed or out of memory fails that request only. The outside sees status 502 or 504; the reason goes to the log.
- **Cores:** big matrix multiplications use one core, or as many as `cores` says. Each may take `memoryMB` once more.
  `accelerator` is `"off"`, `"auto"` or `"webgpu"`; see [Graphics card](#graphics-card).
- **Several requests at once:** while one waits, others run in the same program and see its top-level variables.
- In Go, use `realm.New`, `Add`, `Send` and `Handler`. To do the same with other hosts, see `host.Type`: `program.Revealed("get")` gives
  the types of a ritual, and `Parse` and `Write` turn text into their values and back. Isolation comes from WebAssembly in one process, so for hostile code
  add the protection of the operating system.

## Zed

The extension in `editors/zed` colors `.rit` files, underlines mistakes, says what a name means, goes to where it comes from, offers what could
be written, and has an outline.

1. Run `go run ./editors/zed/setup`. Zed only loads grammars from Git, so this puts a copy into a throwaway
   repository (`editors/.grammar-repo`) and writes `extension.toml`, which points at it. It also makes `extension.wasm`.
2. Run `go install .`, so that Zed finds `ritual` on the `PATH`. If the project folder has a `ritual` from `go build`, that one is used.
   Repeat this after changes to the compiler.
3. In Zed, run `zed: install dev extension` from the command palette and choose `editors/zed`. The first time, Zed
   downloads a C toolchain (wasi-sdk) to compile the grammar. In a folder that is new to it, Zed asks whether you trust it before it starts anything.

What Zed runs is written in Ritual as well: `editors/zed/extension.rit` says how to start [the language server](#other-editors). Zed only loads
WebAssembly components, so `editors/zed/setup/component.go` wraps the compiled program as one. That takes no other language or tool.

The extension also has two themes, **Ritual Night** (dark) and **Ritual Dawn** (light), in `editors/zed/themes/ritual.json`.
Pick one with `theme selector: toggle`. They work for every language, and color ritual's own words by meaning: `immortal`
is gold, `mortal` is ash, `ritual`, `archetype`, `glyph` and `runes` are blood red.

After changing `grammar.js`, run `npx tree-sitter-cli generate --abi 14` in its folder, repeat step 1 and rebuild the
extension in Zed. After changing `extension.rit`, do the same.

## IntelliJ

`editors/intellij` is a plugin for IntelliJ IDEA and the other JetBrains editors, 2026.1 or newer.

1. Run `go run ./editors/intellij/build`. That makes `editors/intellij/ritual.zip` with the Java compiler of an installed
   JetBrains editor, so it needs no Gradle and no JDK. If it finds none, say where one is: `-ide <folder>`.
2. In the editor, open Settings | Plugins, choose Install Plugin from Disk… behind the gear, and pick the zip.

- **Colors:** the same as in Zed, each to be changed in Settings | Editor | Color Scheme | Ritual. The themes **Ritual Night** and
  **Ritual Dawn** are there as well, for the whole window and all languages.
- **Running:** use the arrow next to the first line. It takes the `ritual` program from the project folder, where `go build` puts it, or
  from the `PATH`; the run configuration can name another one, and options such as `-cores 4`. The place in a mistake is a link.
- **Typing:** brackets and quotes close themselves, new lines are indented, and comments work with the usual keys.
- **While you type:** it underlines mistakes, says what a name means when you point at it, goes to where the name comes from (Ctrl+B),
  offers what could be written, and has an outline. That comes from the `ritual` program as well, so run `go build` first, and again
  after changes to the compiler. Only files of an open project get this.

## Other editors

`ritual lsp` is a language server: it talks to an editor over standard input and output in the
[Language Server Protocol](https://microsoft.github.io/language-server-protocol/). Any editor that can start such a server for `.rit` files
gets the same mistakes, explanations, definitions, offers and outline. For Neovim 0.11 or newer:

```lua
vim.filetype.add({ extension = { rit = "ritual" } })
vim.lsp.config("ritual", { cmd = { "ritual", "lsp" }, filetypes = { "ritual" }, root_markers = { ".git" } })
vim.lsp.enable("ritual")
```

It is the compiler itself, which goes on after a mistake instead of stopping. The extensions for Zed and
IntelliJ start it by themselves.

## Layout

| Path | Contents |
| --- | --- |
| `compiler/lexer.go`, `parser.go`, `ast.go` | source text to syntax tree |
| `compiler/checker.go` | names and types |
| `compiler/study.go`, `builtins.go` | going on after a mistake, and what an editor wants to know |
| `lsp/` | the language server, `ritual lsp` |
| `compiler/signals.go` | what curses depend on, and when they are checked |
| `compiler/charms.go` | enchantments and wards on archetypes |
| `compiler/effects.go` | `falter`, `salvage`, `bury`, `coven`, `clash` and the ready-made enchantments |
| `compiler/waiting.go` | how rituals that wait are compiled, and cleanup |
| `compiler/grids.go`, `kernels.go`, `tensors.go` | vectors and matrices: their types and operators, and the functions behind them |
| `compiler/lanes.go`, `lanes_gradients.go` | small vectors such as `float3`, and gradients through them |
| `compiler/whole.go` | calculating with 32 bits: which numbers are ints or floats |
| `compiler/counters.go` | loops that only count: their index is an integer too, so `list[i]` is quick |
| `compiler/gpu.go` | which chants with `@gpu` can run on the graphics card |
| `compiler/shaders.go` | writes their shaders |
| `compiler/backward.go`, `wayback.go` | gradients through them: the shader for the way back, and the program's part |
| `compiler/redo.go`, `owed.go` | doing a chant again that the program did not wait for, and waiting for totals as late as possible |
| `compiler/shapes.go` | shapes and text in order in chants with `@gpu` |
| `compiler/floats.go` | `Math.sin`, `Math.exp` and others with 32 bits |
| `compiler/cards.go` | when a program needs lists back from the graphics card |
| `compiler/flows.go` | `range`, `map`, `filter`, `reduce` and their functions |
| `realm/artifacts.go`, `host/artifact.go` | files in messages and forms |
| `compiler/pipes.go` | pipelines |
| `compiler/anytype.go`, `ready.rit` | rituals for any type, and the ready-made ones |
| `compiler/expand.go` | `transmute`, `condense` and other functions that stand for a piece of code |
| `compiler/tomes.go` | tomes and `sort` |
| `compiler/spirits.go` | spirits, `void`, and what is known after a check |
| `self/` | the whole compiler once more, written in Ritual; tests check that it makes the same files and gives the same messages as the one in Go |
| `examples/grimoire` | a SQL database |
| `examples/hearthwood` | a game |
| `playground/` | a page that runs that compiler in the browser |
| `compiler/sigils.go` | operators for archetypes |
| `compiler/files.go` | programs of several files |
| `compiler/gradients.go` | gradients, `descend` and `adam` |
| `compiler/safetensors.js`, `host/safetensors.go` | safetensors, once for JavaScript and once for Go |
| `compiler/regions.go` | how loops free memory |
| `compiler/codegen.go`, `runtime.go`, `wasm.go` | code generation, built-in helper functions, binary encoder |
| `compiler/jsmodule.go`, `loader.js` | generated JS module and typings; conversion of strings, arrays and archetypes; freeing memory |
| `compiler/formats.js`, `host/toml.go`, `host/csv.go` | TOML and CSV, once for JavaScript and once for Go; tests check that both agree |
| `native/` | native programs: `translate.go` turns wasm into LLVM's language, `tables.go` describes its types, and `runtime/` is what such a program gets from outside, in C |
| `host/` | runs programs inside Go: values, waiting and freeing memory, like `loader.js` |
| `host/cores.go` | big multiplications on several cores |
| `host/chants.go` | chants with `@gpu`: what the graphics card needs, and when it is faster |
| `host/pictures.go` | what a program beholds |
| `host/sent.go`, `gpu/sent.go` | chants that the program does not wait for |
| `host/olds.go` | lists as they were before a chant, for gradients |
| `host/cards.go` | the lists that are on the graphics card, and getting them back |
| `gpu/`, `gpu/shader` | the graphics card for Go, and the shaders for both |
| `compiler/webgpu.js` | the graphics card for JavaScript |
| `realm/`, `examples/realm` | isolated services: virtual files and network, limits; an example |
| `web/index.html`, `web/page.js` | test page, and the functions it provides to the demo |
| `editors/zed`, `editors/tree-sitter-ritual` | Zed extension and its grammar; `extension.rit` starts the language server, and `setup/component.go` wraps it for Zed |
| `editors/intellij` | plugin for JetBrains editors; `Colors.java` does the same as `playground/colors.js` |

## Releases

GitHub runs `.github/workflows/release.yml` on every push to `main`. If the tests pass and each program starts on its own system, a new release
`v0.1.N` comes out, where N counts the runs. For other branches and pull requests, only `test.yml` runs.

## License

Copyright 2026 KAZE. Licensed under the [Apache License 2.0](LICENSE).
