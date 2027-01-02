// The targets of the disaster recovery plan in minutes, hours and days.
// Runs with `pnpm test`.
import assert from "node:assert/strict";
import { test } from "node:test";
import { follow, parseCount, parseSpan, parseSpeed, rpoUnits, rtoUnits, speedDigits, splitAge, splitDuration, splitSpan } from "../src/lib/drpSpan.ts";

test("a target shows in the largest unit that fits it exactly", () => {
  assert.deepEqual(splitSpan(60, rtoUnits), { value: 1, unit: "hours" });
  assert.deepEqual(splitSpan(240, rtoUnits), { value: 4, unit: "hours" });
  assert.deepEqual(splitSpan(4320, rtoUnits), { value: 3, unit: "days" });
  assert.deepEqual(splitSpan(90, rtoUnits), { value: 90, unit: "minutes" });
  assert.deepEqual(splitSpan(15, rtoUnits), { value: 15, unit: "minutes" });
  assert.deepEqual(splitSpan(1500, rtoUnits), { value: 25, unit: "hours" });
  assert.deepEqual(splitSpan(10080, rtoUnits), { value: 7, unit: "days" });
  // A data loss is kept in hours.
  assert.deepEqual(splitSpan(26 * 60, rpoUnits), { value: 26, unit: "hours" });
  assert.deepEqual(splitSpan(192 * 60, rpoUnits), { value: 8, unit: "days" });
  assert.deepEqual(splitSpan(24 * 60, rpoUnits), { value: 1, unit: "days" });
});

test("no target is zero hours", () => {
  assert.deepEqual(splitSpan(0, rtoUnits), { value: 0, unit: "hours" });
  assert.deepEqual(splitSpan(0, rpoUnits), { value: 0, unit: "hours" });
  assert.deepEqual(splitSpan(0, ["minutes"]), { value: 0, unit: "minutes" });
});

test("what someone typed becomes minutes, within the bound", () => {
  assert.equal(parseSpan("4", "hours", 10080), 240);
  assert.equal(parseSpan(" 3 ", "days", 10080), 4320);
  assert.equal(parseSpan("0", "minutes", 10080), 0);
  assert.equal(parseSpan("7", "days", 10080), 10080);
  assert.equal(parseSpan("365", "days", 8760 * 60), 8760 * 60);
  for (const bad of ["", " ", "-1", "1.5", "1,5", "abc", "1e3", "8", "1234567"]) {
    assert.equal(parseSpan(bad, "days", 10080), null, JSON.stringify(bad));
  }
  assert.equal(parseSpan("169", "hours", 10080), null);
  assert.equal(parseSpan("366", "days", 8760 * 60), null);
});

test("what was typed reads back the same", () => {
  for (const [text, unit] of [
    ["45", "minutes"],
    ["4", "hours"],
    ["3", "days"],
  ]) {
    const minutes = parseSpan(text, unit, 10080);
    assert.deepEqual(splitSpan(minutes, rtoUnits), { value: Number(text), unit });
  }
});

test("a target that was the proposal follows a new importance, a typed one stays", () => {
  assert.equal(follow(240, 240, 60), 60);
  assert.equal(follow(30, 240, 60), 30);
  assert.equal(follow(0, 240, 60), 0);
  assert.equal(follow(60, 60, 60), 60);
});

test("a duration splits into days, hours and minutes", () => {
  assert.deepEqual(splitDuration(0), { days: 0, hours: 0, minutes: 0 });
  assert.deepEqual(splitDuration(45), { days: 0, hours: 0, minutes: 45 });
  assert.deepEqual(splitDuration(60), { days: 0, hours: 1, minutes: 0 });
  assert.deepEqual(splitDuration(246), { days: 0, hours: 4, minutes: 6 });
  assert.deepEqual(splitDuration(1440), { days: 1, hours: 0, minutes: 0 });
  assert.deepEqual(splitDuration(4541), { days: 3, hours: 3, minutes: 41 });
  // Never less than nothing, and never a part of a minute.
  assert.deepEqual(splitDuration(-5), { days: 0, hours: 0, minutes: 0 });
  assert.deepEqual(splitDuration(59.6), { days: 0, hours: 1, minutes: 0 });
});

test("the age of a backup is said in hours up to two days, then in days", () => {
  assert.deepEqual(splitAge(0), { value: 0, unit: "hours" });
  assert.deepEqual(splitAge(1), { value: 1, unit: "hours" });
  assert.deepEqual(splitAge(20), { value: 20, unit: "hours" });
  assert.deepEqual(splitAge(30.5), { value: 30.5, unit: "hours" });
  assert.deepEqual(splitAge(47.9), { value: 47.9, unit: "hours" });
  assert.deepEqual(splitAge(47.96), { value: 2, unit: "days" });
  assert.deepEqual(splitAge(48), { value: 2, unit: "days" });
  assert.deepEqual(splitAge(84), { value: 3.5, unit: "days" });
  assert.deepEqual(splitAge(200), { value: 8.3, unit: "days" });
  assert.deepEqual(splitAge(-3), { value: 0, unit: "hours" });
});

test("an upload speed is typed in megabits and kept in kilobits", () => {
  const speed = (text) => parseSpeed(text, 100, 100_000_000);
  assert.equal(speed("20"), 20_000);
  assert.equal(speed(" 37,5 "), 37_500);
  assert.equal(speed("37.5"), 37_500);
  assert.equal(speed("0,1"), 100);
  assert.equal(speed("0.125"), 125);
  assert.equal(speed("100000"), 100_000_000);
  // An empty field is no speed, which is not the same as a wrong one.
  assert.equal(speed(""), 0);
  assert.equal(speed("  "), 0);
  for (const bad of ["0", "0,05", "100001", "-5", "abc", "1e3", "1,2345", "1.000,5", "20 Mbit", ","]) {
    assert.equal(speed(bad), null, JSON.stringify(bad));
  }
});

test("a speed shows with the decimals it needs", () => {
  assert.equal(speedDigits(20_000), 0);
  assert.equal(speedDigits(37_500), 1);
  assert.equal(speedDigits(1_250), 2);
  assert.equal(speedDigits(125), 3);
});

test("a count is a whole number within its bounds", () => {
  assert.equal(parseCount("7", 0, 999), 7);
  assert.equal(parseCount(" 0 ", 0, 999), 0);
  assert.equal(parseCount("999", 0, 999), 999);
  assert.equal(parseCount("8007", 1, 65535), 8007);
  assert.equal(parseCount("007", 0, 999), 7);
  for (const bad of ["", " ", "-1", "+1", "1.5", "1,5", "1e2", "abc", "1000", "1234567890"]) {
    assert.equal(parseCount(bad, 0, 999), null, JSON.stringify(bad));
  }
  assert.equal(parseCount("0", 1, 65535), null);
  assert.equal(parseCount("65536", 1, 65535), null);
});
