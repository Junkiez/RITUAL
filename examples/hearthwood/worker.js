// Makes sounds beside the game. Each one is made once.

// Loading takes a moment, and what is asked for in the meantime would be lost if nobody listened yet.
const ready = import("./sounds.js");

onmessage = async ({ data: { kind, name } }) => {
  const { musicOf, names, rate, soundOf } = await ready;
  for (const n of kind === "all" ? names() : [name]) {
    const samples = kind === "music" ? musicOf(n) : soundOf(n);
    postMessage({ kind: kind === "music" ? "music" : "sound", name: n, samples, rate: rate() }, [samples.buffer]);
  }
};
