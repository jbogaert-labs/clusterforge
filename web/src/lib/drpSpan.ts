// The targets of the disaster recovery plan in the units people think in:
// the server keeps a recovery time in minutes and a data loss in hours, the
// page shows "3 days" and lets you type it that way. No React and no
// imports, so `pnpm test` runs this file as it is.

export type SpanUnit = "minutes" | "hours" | "days";

export type Span = { value: number; unit: SpanUnit };

export const minutesIn: Record<SpanUnit, number> = { minutes: 1, hours: 60, days: 1440 };

// The units a field offers, smallest first. A data loss is kept in hours, so
// it has no minutes.
export const rtoUnits: SpanUnit[] = ["minutes", "hours", "days"];
export const rpoUnits: SpanUnit[] = ["hours", "days"];

// splitSpan gives a number of minutes in the largest of the units that fits
// it exactly: 4320 is 3 days, 240 is 4 hours, 90 stays 90 minutes. Zero (no
// target) is zero hours.
export function splitSpan(minutes: number, units: SpanUnit[]): Span {
  if (minutes > 0) {
    for (const unit of [...units].reverse()) {
      if (minutes % minutesIn[unit] === 0) return { value: minutes / minutesIn[unit], unit };
    }
  }
  const unit = units.includes("hours") ? "hours" : units[0];
  return { value: minutes > 0 ? minutes / minutesIn[unit] : 0, unit };
}

// parseSpan reads what someone typed: a whole number of at least zero, in a
// unit. It gives the minutes, or null for anything else and for more than
// maxMinutes.
export function parseSpan(text: string, unit: SpanUnit, maxMinutes: number): number | null {
  const t = text.trim();
  if (!/^\d{1,6}$/.test(t)) return null;
  const minutes = Number(t) * minutesIn[unit];
  return minutes <= maxMinutes ? minutes : null;
}

// follow says what a target becomes when the importance of an app changes:
// a target that was the proposal of the old level follows to the proposal
// of the new one, a target someone typed stays.
export function follow(current: number, oldProposal: number, newProposal: number): number {
  return current === oldProposal ? newProposal : current;
}

// splitDuration gives how long something takes in days, hours and minutes:
// 4541 minutes is 3 days, 3 hours and 41 minutes.
export function splitDuration(minutes: number): { days: number; hours: number; minutes: number } {
  const m = Math.max(0, Math.round(minutes));
  return { days: Math.floor(m / 1440), hours: Math.floor((m % 1440) / 60), minutes: m % 60 };
}

// splitAge gives the age of a backup in the unit people say it in: hours up
// to two days and days after that, with one decimal at most.
export function splitAge(hours: number): { value: number; unit: "hours" | "days" } {
  const h = Math.max(0, hours);
  if (Math.round(h * 10) < 480) return { value: Math.round(h * 10) / 10, unit: "hours" };
  return { value: Math.round((h / 24) * 10) / 10, unit: "days" };
}

// parseSpeed reads an upload speed as someone types it: megabits a second,
// with a comma or a point and at most three decimals. It gives kbit/s, zero
// for an empty field (no speed given), and null for anything else and for a
// speed outside the bounds.
export function parseSpeed(text: string, minKbit: number, maxKbit: number): number | null {
  const t = text.trim();
  if (t === "") return 0;
  if (!/^\d{1,6}([.,]\d{1,3})?$/.test(t)) return null;
  const kbit = Math.round(Number(t.replace(",", ".")) * 1000);
  return kbit >= minKbit && kbit <= maxKbit ? kbit : null;
}

// speedDigits says how many decimals a speed in kbit/s needs to read in
// megabits without losing anything: 20000 needs none, 37500 one.
export function speedDigits(kbit: number): number {
  if (kbit % 1000 === 0) return 0;
  if (kbit % 100 === 0) return 1;
  return kbit % 10 === 0 ? 2 : 3;
}

// parseCount reads a whole number as someone types it, from min to max. It
// gives null for anything else: an empty field, a sign, decimals.
export function parseCount(text: string, min: number, max: number): number | null {
  const t = text.trim();
  if (!/^\d{1,9}$/.test(t)) return null;
  const n = Number(t);
  return n >= min && n <= max ? n : null;
}
