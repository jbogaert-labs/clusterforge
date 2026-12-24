// Waar de loginpagina na het inloggen heen stuurt. Draait met `pnpm test`.
import assert from "node:assert/strict";
import { test } from "node:test";
import { returnPath } from "../src/lib/returnPath.ts";

const origin = "https://cf.example.com";
const to = (terug) => returnPath(`?terug=${encodeURIComponent(terug)}`, origin);

test("een pagina van ClusterForge blijft zoals ze is", () => {
  for (const p of ["/", "/nodes", "/clusters/detail?id=1&tab=nodes", "/instellingen#tweestap", "/logboek?q=a%2F%2Fb"]) assert.equal(to(p), p);
  assert.equal(returnPath("", origin), "/");
});

test("een ander adres wordt de startpagina", () => {
  for (const p of [
    "https://evil.example.com/",
    "//evil.example.com",
    "/\\evil.example.com",
    "/\t/evil.example.com",
    "/\n/evil.example.com",
    "/\r\\evil.example.com",
    "/.//evil.example.com",
    "/a/..//evil.example.com",
    "/x\\..\\\\evil.example.com",
    "//%",
    "javascript:alert(1)",
    "/login?terug=/nodes",
    "/api/v1/auth/oidc/start",
  ]) assert.equal(to(p), "/", JSON.stringify(p));
});
