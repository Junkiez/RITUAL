# Hearthwood

A game, written in Ritual from its first pixel to its last note: a world to explore, trees to fell, houses to build, and an old fire to light again.
There are no pictures and no sound files. All drawings are letters in the code, and all sounds and music are worked out when the game begins.

```
ritual build examples/hearthwood/hearthwood.rit
ritual build examples/hearthwood/sounds.rit
ritual serve examples/hearthwood
```

Then open <http://localhost:8080>. The browser keeps up to three games.

| Keys | |
| --- | --- |
| W A S D, arrows | walk |
| mouse | aim; the left button uses what is in the hand, the right one touches |
| Space, E | the same, straight ahead: use, and touch (talk, open, sleep, pluck) |
| 1 – 9, wheel | what is in the hand |
| Shift | roll out of the way |
| Tab, M, J, H, Esc | bag and crafting, map, journal, help, pause |

## What is in it

- **The world** has 384 × 384 tiles on three levels: the surface with fourteen kinds of land and water, caves, and the depths. Each number gives another one, with
  five settlements, four dungeons, ruins, goblin camps and shrines, and roads between them.
- **Living in it:** 98 things to find or place, 210 items, 146 recipes, fields that grow, animals, fishing, weather, day and night, hunger, cold and heat.
- **Creatures:** 29 kinds with their own ways of fighting, and one that waits at the end of each dungeon.
- **People:** 18 villagers with houses, habits and shops, and 28 quests, eight of which are the story.

## How it works

| Folder | Contents |
| --- | --- |
| `base/` | random numbers, noise, bytes, finding ways, and what the player pressed |
| `art/` | the palette, all sprites, letters, and how grounds, walls and roofs are painted |
| `data/` | grounds, things, items, recipes, loot, creatures, people and quests |
| `world/` | how a world is made: land, rivers, villages, caves, dungeons, roads |
| `play/` | the rules. `game.rit` takes one small step at a time, and `state.rit` holds all that is going on |
| `ui/` | drawing the world, light, the display, and every menu |
| `sound/` | waves, strings, sounds, and music that composes itself |
| `tests/` | see below |

`hearthwood.rit` is the only file that knows of the page. It gets keys and the mouse from `page.js`, and gives back one picture for each call of `draw`.
Everything below it is a plain program without a browser, which is why tests can play it.

A picture of 480 × 270 pixels takes about 5 ms on one core, without the graphics card, and a new world about a second. A saved game holds the number of the
world and what has changed since, in a few kilobytes. If you change how worlds are made, older saved games no longer fit theirs.

## Tests

`go test ./examples/hearthwood` runs all of these. Each is also a program of its own: `ritual run examples/hearthwood/tests/day.rit`.

| Suite | |
| --- | --- |
| `world` | in 14 worlds, every person, monster, dungeon and golden chest can be reached |
| `story` | every item can be had, every quest can be finished, and saving keeps all of it |
| `day` | somebody with empty hands plays the first day with keys and mouse: chest, trees, tools, village, first quest, night |
| `fights` | a clumsy player against every creature and the four at the end |
| `hazard` | random keys and clicks: nothing breaks |
| `menus` | thousands of random clicks in bags and chests: nothing appears, and nothing gets lost |
