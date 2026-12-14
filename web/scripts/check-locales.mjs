// Controleert de vertaalbestanden (meertaligheid 13/12): elke taal heeft
// dezelfde sleutels als en.json, geen lege tekst, en dezelfde {variabelen}.
// Elke t("sleutel") met een vaste sleutel in de code bestaat in en.json.
import { readFileSync, readdirSync, statSync } from "node:fs";
import { join } from "node:path";

const dir = new URL("../src/locales/", import.meta.url).pathname;
const load = (f) => JSON.parse(readFileSync(join(dir, f), "utf8"));
const en = load("en.json");
const vars = (s) => [...s.matchAll(/\{(\w+)\}/g)].map((m) => m[1]).sort().join(",");
let bad = 0;
const fail = (msg) => {
  console.error(msg);
  bad++;
};
for (const f of readdirSync(dir).filter((f) => f.endsWith(".json"))) {
  const d = load(f);
  for (const k of Object.keys(en)) {
    if (!(k in d)) fail(`${f}: sleutel ontbreekt: ${k}`);
    else if (!String(d[k]).trim()) fail(`${f}: lege tekst: ${k}`);
    else if (vars(d[k]) !== vars(en[k])) fail(`${f}: andere variabelen in ${k}`);
  }
  for (const k of Object.keys(d)) if (!(k in en)) fail(`${f}: sleutel niet in en.json: ${k}`);
}
const walk = (p) => (statSync(p).isDirectory() ? readdirSync(p).flatMap((c) => walk(join(p, c))) : [p]);
const src = new URL("../src/", import.meta.url).pathname;
for (const file of walk(src).filter((p) => /\.(tsx?|mjs)$/.test(p) && !p.endsWith("schema.ts"))) {
  const text = readFileSync(file, "utf8");
  for (const m of text.matchAll(/\btr?\("([a-zA-Z][\w.]*)"/g)) {
    if (!(m[1] in en)) fail(`${file}: onbekende sleutel ${m[1]}`);
  }
}
if (bad) {
  console.error(`${bad} fout(en) in de vertalingen`);
  process.exit(1);
}
console.log(`vertalingen in orde (${Object.keys(en).length} sleutels)`);
