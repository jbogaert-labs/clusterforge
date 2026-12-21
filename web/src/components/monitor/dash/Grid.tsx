"use client";

import { useEffect, useRef, useState, type ReactNode, type PointerEvent as ReactPointerEvent } from "react";
import { COLS, GAP_PX, ROW_PX, moveBox, type Box } from "@/lib/dashboards";
import { tr } from "@/lib/tr";

// Grid lays the panels of a dashboard out on 12 columns. While editing, a
// panel moves by dragging its title bar and resizes by dragging its
// bottom-right corner; the panels it lands on move down. On a narrow
// screen the panels stack in their order.

export function Grid({
  boxes,
  editing,
  onChange,
  render,
}: {
  boxes: Box[];
  editing: boolean;
  onChange: (boxes: Box[]) => void;
  render: (id: string, size: { height: number; dragHandle: string }) => ReactNode;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(0);
  const [live, setLive] = useState<Box[] | null>(null);
  const [active, setActive] = useState<string | null>(null);
  const drag = useRef<{ id: string; mode: "move" | "size"; sx: number; sy: number; start: Box } | null>(null);

  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const ro = new ResizeObserver(() => setWidth(el.clientWidth));
    ro.observe(el);
    setWidth(el.clientWidth);
    return () => ro.disconnect();
  }, []);

  const narrow = width > 0 && width < 720;
  const colW = (width - GAP_PX * (COLS - 1)) / COLS;
  const shown = live ?? boxes;

  const begin = (e: ReactPointerEvent, id: string, mode: "move" | "size") => {
    if (!editing || narrow) return;
    const target = e.target as HTMLElement;
    if (mode === "move" && target.closest("button,a,input,select")) return;
    const start = boxes.find((b) => b.id === id);
    if (!start) return;
    e.preventDefault();
    (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
    drag.current = { id, mode, sx: e.clientX, sy: e.clientY, start };
    setActive(id);
    setLive(boxes);
  };
  const move = (e: ReactPointerEvent) => {
    const d = drag.current;
    if (!d) return;
    const dx = Math.round((e.clientX - d.sx) / (colW + GAP_PX));
    const dy = Math.round((e.clientY - d.sy) / (ROW_PX + GAP_PX));
    const b =
      d.mode === "move"
        ? { ...d.start, x: d.start.x + dx, y: d.start.y + dy }
        : { ...d.start, w: Math.min(COLS - d.start.x, d.start.w + dx), h: d.start.h + dy };
    setLive(moveBox(boxes, b));
  };
  const end = () => {
    if (!drag.current) return;
    drag.current = null;
    setActive(null);
    if (live && JSON.stringify(live) !== JSON.stringify(boxes)) onChange(live);
    setLive(null);
  };

  if (narrow) {
    const order = [...boxes].sort((a, b) => a.y - b.y || a.x - b.x);
    return (
      <div ref={ref} className="space-y-4">
        {order.map((b) => (
          <div key={b.id} style={{ height: Math.max(b.h, 5) * ROW_PX }}>
            {render(b.id, { height: Math.max(b.h, 5) * ROW_PX, dragHandle: "" })}
          </div>
        ))}
      </div>
    );
  }
  const rows = shown.reduce((m, b) => Math.max(m, b.y + b.h), 0);
  return (
    <div
      ref={ref}
      className="relative"
      style={{ height: rows * (ROW_PX + GAP_PX) }}
      onPointerMove={move}
      onPointerUp={end}
      onPointerCancel={end}
    >
      {width > 0 &&
        shown.map((b) => {
          const height = b.h * ROW_PX + (b.h - 1) * GAP_PX;
          const moving = active === b.id;
          return (
            <div
              key={b.id}
              className={`absolute ${moving ? "z-10 opacity-90" : "transition-[left,top,width,height] duration-150"}`}
              style={{
                left: b.x * (colW + GAP_PX),
                top: b.y * (ROW_PX + GAP_PX),
                width: b.w * colW + (b.w - 1) * GAP_PX,
                height,
              }}
              onPointerDown={(e) => {
                if ((e.target as HTMLElement).closest("[data-drag-handle]")) begin(e, b.id, "move");
              }}
            >
              {render(b.id, { height, dragHandle: editing ? "cursor-move select-none" : "" })}
              {editing && (
                <div
                  role="separator"
                  aria-label={tr("p.monitor.dash2_resize")}
                  className="absolute bottom-0 right-0 h-4 w-4 cursor-se-resize rounded-br-lg border-b-2 border-r-2 border-slate-400"
                  onPointerDown={(e) => begin(e, b.id, "size")}
                />
              )}
            </div>
          );
        })}
    </div>
  );
}
