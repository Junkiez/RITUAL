// Reports the invalid WebAssembly files in a folder: node validate.mjs folder
import { readdirSync, readFileSync } from "node:fs";

for (const file of readdirSync(process.argv[2])) {
  try {
    new WebAssembly.Module(readFileSync(`${process.argv[2]}/${file}`));
  } catch (err) {
    console.log(file, err.message);
  }
}
