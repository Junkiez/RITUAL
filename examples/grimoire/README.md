# Grimoire

A SQL database, written in Ritual from the first byte of its files to its HTTP service. It has no other parts: the only things it summons are four
rituals that read and write whole files.

```
ritual realm examples/grimoire/realm.json
```

Then open <http://localhost:8095/grimoire/>, load the sample (an apothecary with 2,000 orders) and try its queries. A CSV, JSON or SQL file can be
dropped on the page. The files of the database are in `data/db`; delete that folder to start anew.

To run a script without a server, put it into `data/script.sql`:

```
ritual run examples/grimoire/run.rit -files examples/grimoire/data
```

## In a program

```ts
summon { Fault } from "./base/fault.rit";
summon { real, text } from "./base/values.rit";
summon { newDisk } from "./store/disk.rit";
summon { connect, execute, openDatabase } from "./engine.rit";

ritual main() falters Fault {
  immortal s = connect(openDatabase(newDisk()));
  execute(s, "CREATE TABLE stars (name TEXT PRIMARY KEY, size REAL)", []);
  execute(s, "INSERT INTO stars VALUES (?, ?)", [text("Sirius"), real(1.7)]);
  immortal rows = execute(s, "SELECT * FROM stars", [])[0].rows;
}
```

A `Disk` is only a tome of files. `server/folder.rit` copies what changes to real ones, in the same order.

## What it understands

- **Queries:** all kinds of joins, subqueries anywhere (also those that depend on the row outside), `WITH` and `WITH RECURSIVE`, `GROUP BY` with `HAVING`,
  window functions with frames, `UNION`, `INTERSECT` and `EXCEPT`, `ORDER BY`, `LIMIT`, `VALUES`, and `generate_series`.
- **Changes:** `INSERT` with `ON CONFLICT`, `UPDATE … FROM`, `DELETE`, each with `RETURNING`.
- **Rules:** `PRIMARY KEY`, `UNIQUE`, `NOT NULL`, `CHECK`, `DEFAULT`, and `FOREIGN KEY` with `CASCADE`, `SET NULL` and `SET DEFAULT`.
- **Tables:** `CREATE`, `ALTER` and `DROP`, indexes over one or more columns, and views.
- **Transactions:** `BEGIN`, `COMMIT`, `ROLLBACK`, and savepoints. Readers see what was there when they began. One writes at a time.
- **Types:** `INTEGER` (up to 2⁵³), `REAL`, `TEXT`, `BOOLEAN`, `DATE` and `TIMESTAMP`. JSON is text with functions for it.
- **110 functions** for words, regular expressions, numbers, dates and JSON; `query/signatures.rit` lists them.
- **Looking inside:** `EXPLAIN`, `EXPLAIN ANALYZE`, `ANALYZE`, `SHOW TABLES`, `SHOW COLUMNS FROM x`, `SHOW CREATE x`, `CHECK DATABASE` and `VACUUM`.

What it lacks: indexes over expressions or parts of a table, triggers, users and rights, and several writers at once. The whole database is held in memory.

## How it works

| Folder | Contents |
| --- | --- |
| `base/` | faults, words, bytes, and the values of SQL with their order and arithmetic |
| `sql/` | tokens, the parser, its tree, and the way back to SQL |
| `store/` | pages that are copied when they change, B-trees, the log and checkpoints |
| `query/` | names and types (`bind`), the order of joins and the choice of indexes (`joins`), running a plan (`run`), changes, and definitions |
| `io/` | JSON, CSV, import, export, and a dump as SQL |
| `server/` | the HTTP service |

A page never changes once it is committed: whoever writes makes new ones, up to the root of the tree. A commit is one file with the new pages and a
checksum. If the power fails while it is written, the checksum is wrong and the commit never happened. Now and then, a checkpoint moves the log into the page files.

## Tests

`go test ./examples/grimoire` runs all of `tests/` and the service. Among them:

- `crash.rit` cuts the power after each write of a random history, and in the middle of it, and compares what is left.
- `fuzz1.rit` to `fuzz6.rit` ask 1,200 random queries, each once as it is and once so that no index and no clever join can be used, and compare the answers.
- `speed.rit` is not a test. With 100,000 rows, on an ordinary computer: insert 1.2 s, count 18 ms, group 74 ms, join with 10,000 rows 0.2 s,
  sort 65 ms, find by index 1 ms.
