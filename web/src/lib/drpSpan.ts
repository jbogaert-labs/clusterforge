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
