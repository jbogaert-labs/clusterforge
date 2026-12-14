// Schermafbeeldingen en een demo-GIF met demo-gegevens.
//
//   pnpm build && node demo/capture.mjs [uitmap]
//
// Serveert de statische build (out/), beantwoordt elke API-aanroep met de
// verzonnen gegevens uit fixtures.mjs (geen server, database of echte
// omgeving nodig) en schrijft per taal PNG's plus demo.gif (ffmpeg).
import { execFileSync } from "node:child_process";
import { mkdirSync, readdirSync, renameSync, rmSync } from "node:fs";
import { createRequire } from "node:module";
import { join } from "node:path";
import { me, routes } from "./fixtures.mjs";
import { serve } from "./serve.mjs";

const { chromium } = createRequire(import.meta.url)("playwright");
const here = new URL(".", import.meta.url).pathname;
const outDir = process.argv[2] ?? join(here, "../../docs/assets/screenshots");
mkdirSync(outDir, { recursive: true });

const shots = [
  { path: "/", name: "overview" },
  { path: "/clusters", name: "clusters" },
  { path: "/nodes", name: "nodes" },
  { path: "/updates", name: "updates" },
  { path: "/back-ups", name: "backups" },
];

const srv = await serve(join(here, "../out"));
const base = `http://127.0.0.1:${srv.address().port}`;
const browser = await chromium.launch();
const unknown = new Set();
// Onderdelen die de demo niet toont (plugin uit).
const missing = new Set(["/api/v1/soc"]);

async function context(locale, video) {
  const ctx = await browser.newContext({
    viewport: { width: 1440, height: 900 },
    deviceScaleFactor: video ? 1 : 2,
    colorScheme: "light",
    locale: locale === "nl" ? "nl-BE" : "en-GB",
    ...(video ? { recordVideo: { dir: video, size: { width: 1280, height: 800 } } } : {}),
  });
  await ctx.addInitScript((l) => {
    window.localStorage.setItem("cf-locale", l);
    window.localStorage.setItem("cf-help", "off");
  }, locale);
  await ctx.route("**/api/v1/**", (route) => {
    const req = route.request();
    const u = new URL(req.url());
    const key = `${req.method()} ${u.pathname}`;
    if (u.pathname === "/api/v1/stream") return route.abort();
    if (u.pathname === "/api/v1/auth/me") return route.fulfill({ json: me(locale) });
    if (key in routes) return route.fulfill({ json: routes[key] });
    if (missing.has(u.pathname)) return route.fulfill({ status: 404, json: { error: "plugin_off" } });
    unknown.add(key);
    return route.fulfill({ json: req.method() === "GET" ? { items: [] } : {} });
  });
  return ctx;
}

for (const locale of ["en", "nl"]) {
  const ctx = await context(locale);
  const page = await ctx.newPage();
  for (const s of shots) {
    await page.goto(base + s.path);
    await page.waitForLoadState("networkidle");
    await page.waitForTimeout(800);
        // Engels zonder taal in de naam (README.md), Nederlands met .nl (README.nl.md).
    const file = locale === "en" ? `${s.name}.png` : `${s.name}.${locale}.png`;
    await page.screenshot({ path: join(outDir, file) });
    console.log(file);
  }
  await ctx.close();
}

// Demo-GIF: door het menu naar clusters, nodes en Over & updates.
const vdir = join(here, ".video");
rmSync(vdir, { recursive: true, force: true });
const ctx = await context("en", vdir);
const page = await ctx.newPage();
for (const s of shots) {
  await page.goto(base + s.path);
  await page.waitForLoadState("networkidle");
  await page.waitForTimeout(1800);
  await page.mouse.wheel(0, 300);
  await page.waitForTimeout(900);
}
await ctx.close();
const webm = readdirSync(vdir).find((f) => f.endsWith(".webm"));
if (webm) {
  const src = join(vdir, webm);
  const palette = join(vdir, "palette.png");
  execFileSync("ffmpeg", ["-y", "-loglevel", "error", "-i", src, "-vf", "fps=8,scale=960:-1:flags=lanczos,palettegen", palette]);
  execFileSync("ffmpeg", ["-y", "-loglevel", "error", "-i", src, "-i", palette, "-lavfi", "fps=8,scale=960:-1:flags=lanczos[x];[x][1:v]paletteuse", join(outDir, "demo.gif")]);
  renameSync(src, join(outDir, "demo.webm"));
  console.log("demo.gif");
}
rmSync(vdir, { recursive: true, force: true });
if (unknown.size) console.log("zonder demo-gegevens (lege lijst):", [...unknown].sort().join(", "));
await browser.close();
srv.close();
