// The list under Settings → Plugins: search, filters, groups and what goes on
// or off together. Runs with `pnpm test`.
import assert from "node:assert/strict";
import { test } from "node:test";
import { alongWith, filterCounts, fold, groupPlugins, matchesPlugin, passesFilter } from "../src/lib/pluginList.ts";

const plugin = (key, over = {}) => ({
  key,
  name: key,
  description: "",
  group: "other",
  enabled: false,
  new: false,
  experimental: false,
  requires: [],
  ...over,
});

const keys = (list) => list.map((p) => p.key).join(" ");

test("a search finds words in the name, the key and the description, without accents or capitals", () => {
  const p = plugin("veiligheidskopie", {
    name: "Veiligheidskopie vóór updates",
    description: "Bij Bijwerken de vinkjes Snapshot vooraf en Dump vooraf.",
  });
  assert.equal(fold("Vóór ÉÉN"), "voor een");
  for (const q of ["", "  ", "veilig", "VOOR updates", "snapshot dump", "veiligheidskopie", "dump  veilig"]) {
    assert.equal(matchesPlugin(p, q), true, JSON.stringify(q));
  }
  for (const q of ["firewall", "snapshot firewall", "veiligheidskopies"]) {
    assert.equal(matchesPlugin(p, q), false, JSON.stringify(q));
  }
});

test("the filters and their counts", () => {
  const list = [
    plugin("a", { enabled: true }),
    plugin("b", { new: true }),
    plugin("c", { experimental: true, enabled: true }),
    plugin("d", { experimental: true, new: true }),
    plugin("e", { experimental: undefined }),
  ];
  assert.deepEqual(filterCounts(list), { all: 5, on: 2, off: 3, new: 2, experimental: 2 });
  assert.equal(keys(list.filter((p) => passesFilter(p, "off"))), "b d e");
  assert.equal(keys(list.filter((p) => passesFilter(p, "new"))), "b d");
  assert.deepEqual(filterCounts([]), { all: 0, on: 0, off: 0, new: 0, experimental: 0 });
});

test("groups follow the order of the server, an unknown group comes last and an empty one is left out", () => {
  const list = [
    plugin("net", { group: "network" }),
    plugin("mon", { group: "monitoring", enabled: true }),
    plugin("later", { group: "brand-new" }),
    plugin("mon-extra", { group: "monitoring" }),
  ];
  const groups = groupPlugins(list, ["monitoring", "security", "network", "other"]);
  assert.deepEqual(
    groups.map((g) => [g.group, keys(g.plugins), g.on]),
    [
      ["monitoring", "mon mon-extra", 1],
      ["network", "net", 0],
      ["brand-new", "later", 0],
    ],
  );
  assert.deepEqual(groupPlugins([], ["monitoring"]), []);
});

test("turning on names what the plugin requires and is off, the deepest first", () => {
  const list = [
    plugin("a"),
    plugin("b", { requires: ["a"] }),
    plugin("c", { requires: ["a"], enabled: true }),
    plugin("d", { requires: ["b", "c"] }),
    plugin("e"),
  ];
  assert.equal(keys(alongWith(list, "d", true)), "a b");
  assert.equal(keys(alongWith(list, "b", true)), "a");
  assert.equal(keys(alongWith(list, "a", true)), "");
  assert.equal(keys(alongWith(list, "e", true)), "");
  assert.equal(keys(alongWith(list, "unknown", true)), "");
  // A plugin the list does not know is skipped, not a crash.
  assert.equal(keys(alongWith([plugin("x", { requires: ["gone"] })], "x", true)), "");
});

test("turning off names what requires the plugin and is on, the furthest first", () => {
  const list = [
    plugin("a", { enabled: true }),
    plugin("b", { requires: ["a"], enabled: true }),
    plugin("c", { requires: ["a"] }),
    plugin("d", { requires: ["b", "c"], enabled: true }),
    plugin("e", { enabled: true }),
  ];
  assert.equal(keys(alongWith(list, "a", false)), "d b");
  assert.equal(keys(alongWith(list, "b", false)), "d");
  assert.equal(keys(alongWith(list, "d", false)), "");
  assert.equal(keys(alongWith(list, "e", false)), "");
});
