# Files and services

## Files

A program sees no files unless you give it a folder:

```
ritual run examples/mnist/check.rit -files examples/mnist/data
```

It may then summon `read`, `write`, `erase` and `list`, described under [Realm](#realm). `read` gives `words`, `byte[]` or an `artifact`, whatever the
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
  `accelerator` is `"off"`, `"auto"` or `"webgpu"`; see [Graphics card](graphics.md).
- **Several requests at once:** while one waits, others run in the same program and see its top-level variables.
- In Go, use `realm.New`, `Add`, `Send` and `Handler`. To do the same with other hosts, see `host.Type`: `program.Revealed("get")` gives
  the types of a ritual, and `Parse` and `Write` turn text into their values and back. Isolation comes from WebAssembly in one process, so for hostile code
  add the protection of the operating system.
