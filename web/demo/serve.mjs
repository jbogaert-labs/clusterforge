// Statische server voor web/out (Next export): /pad → pad.html.
import { createServer } from "node:http";
import { readFile, stat } from "node:fs/promises";
import { extname, join } from "node:path";

const types = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".txt": "text/plain", ".json": "application/json", ".woff2": "font/woff2", ".png": "image/png", ".ico": "image/x-icon" };

export function serve(root, port = 0) {
  const srv = createServer(async (req, res) => {
    const path = decodeURIComponent(new URL(req.url, "http://x").pathname);
    const tries = path.endsWith("/") ? [join(root, path, "index.html")] : [join(root, path), join(root, path + ".html"), join(root, path, "index.html")];
    for (const f of tries) {
      try {
        if ((await stat(f)).isFile()) {
          res.writeHead(200, { "content-type": types[extname(f)] ?? "application/octet-stream" });
          res.end(await readFile(f));
          return;
        }
      } catch {}
    }
    res.writeHead(404);
    res.end("niet gevonden");
  });
  return new Promise((ok) => srv.listen(port, "127.0.0.1", () => ok(srv)));
}
