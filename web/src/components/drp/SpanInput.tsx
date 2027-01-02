"use client";

import { Input, Select } from "@/components/ui";
import { unitLabel } from "@/lib/drp";
import type { SpanUnit } from "@/lib/drpSpan";

// SpanInput is a duration as people type it: a number and a unit. What was
// typed is kept as text, so a half-typed number does not jump.
export function SpanInput({
  label,
  unitLabelText,
  text,
  unit,
  units,
  invalid,
  onText,
  onUnit,
}: {
  label: string;
  unitLabelText: string;
  text: string;
  unit: SpanUnit;
  units: SpanUnit[];
  invalid: boolean;
  onText: (v: string) => void;
  onUnit: (u: SpanUnit) => void;
}) {
  return (
    <div className="flex items-center gap-1.5">
      {/* The field fills what it is given, so its width is that of this box. */}
      <div className="w-20 shrink-0">
        <Input
          aria-label={label}
          aria-invalid={invalid}
          inputMode="numeric"
          className={invalid ? "border-red-500 dark:border-red-500" : undefined}
          value={text}
          onChange={(e) => onText(e.target.value)}
        />
      </div>
      <Select aria-label={unitLabelText} className="w-28" value={unit} onChange={(e) => onUnit(e.target.value as SpanUnit)}>
        {units.map((u) => (
          <option key={u} value={u}>
            {unitLabel(u)}
          </option>
        ))}
      </Select>
    </div>
  );
}
