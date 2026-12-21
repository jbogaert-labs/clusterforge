"use client";

import { useEffect, useMemo, useRef } from "react";
import type { MonMap3D, MonMap3DNode } from "@/lib/monitor";

// Map3DCanvas draws the network graph in 3D on a plain 2D canvas: every
// network is a horizontal plane, stacked from low to high address, with
// its hub in the middle and its hosts and devices on a spiral around it.
// Clusters float above their members, firewalls stand to the left and
// proxies to the right of the stack. Drag to turn, scroll to zoom.
// There is no 3D library: points are rotated and projected by hand, which
// is plenty for a few thousand dots and lines.

type Vec = { x: number; y: number; z: number };
export type Placed = MonMap3DNode & { p: Vec };

const MIN_LAYER_GAP = 140;
const SPACING = 26;

export const severityColors = [
  "#94a3b8", // 0 not classified
  "#60a5fa", // 1 information
  "#facc15", // 2 warning
  "#fb923c", // 3 average
  "#ef4444", // 4 high
  "#b91c1c", // 5 disaster
];

const kindColors: Record<string, string> = {
  host: "#22c55e",
  device: "#94a3b8",
  cluster: "#a78bfa",
  proxy: "#38bdf8",
  firewall: "#f97316",
  network: "#64748b",
};

export function nodeColor(n: MonMap3DNode): string {
  if (n.severity >= 0 && n.kind !== "network") {
    return severityColors[Math.min(n.severity, 5)];
  }
  if (n.kind === "network" && n.severity >= 0) {
    return severityColors[Math.min(n.severity, 5)];
  }
  return kindColors[n.kind] ?? "#94a3b8";
}

function nodeSize(n: MonMap3DNode): number {
  switch (n.kind) {
    case "network":
      return 9;
    case "cluster":
    case "firewall":
    case "proxy":
      return 8;
    case "device":
      return 3.5;
  }
  return 5.5;
}

// layout places every node; layer "" (hosts known by name only) gets its
// own plane at the bottom.
export function layout(
  data: MonMap3D,
  noLayerLabel: string,
): {
  nodes: Placed[];
  planes: { id: string; label: string; y: number; r: number }[];
} {
  const layerIds = data.layers.map((l) => l.id);
  const loose = data.nodes.filter(
    (n) => n.layer === "" && (n.kind === "host" || n.kind === "device"),
  );
  if (loose.length > 0) layerIds.unshift("");
  // Layers sit further apart when they are wide, so they do not overlap
  // in the default view.
  let widest = 0;
  for (const id of layerIds) {
    const n = data.nodes.filter(
      (x) => x.layer === id && (x.kind === "host" || x.kind === "device"),
    ).length;
    widest = Math.max(widest, SPACING * Math.sqrt(n + 2) + 20);
  }
  const gap = Math.max(MIN_LAYER_GAP, widest * 0.75);
  const yOf = new Map<string, number>();
  layerIds.forEach((id, i) =>
    yOf.set(id, (i - (layerIds.length - 1) / 2) * gap),
  );
  const pos = new Map<string, Vec>();
  const radius = new Map<string, number>();
  for (const id of layerIds) {
    const members = data.nodes
      .filter(
        (n) => n.layer === id && (n.kind === "host" || n.kind === "device"),
      )
      // Hosts on the inside, then by address.
      .sort(
        (a, b) =>
          (a.kind === "host" ? 0 : 1) - (b.kind === "host" ? 0 : 1) ||
          a.address.localeCompare(b.address, undefined, { numeric: true }),
      );
    const y = yOf.get(id) ?? 0;
    members.forEach((n, k) => {
      const r = SPACING * Math.sqrt(k + 1.5);
      const a = (k + 1) * 2.39996; // golden angle
      pos.set(n.id, { x: r * Math.cos(a), y, z: r * Math.sin(a) });
    });
    radius.set(id, SPACING * Math.sqrt(members.length + 2) + 20);
    pos.set(id, { x: 0, y, z: 0 });
  }
  const maxR = Math.max(120, ...radius.values());
  // Clusters: above the middle of their members.
  const links = new Map<string, string[]>();
  for (const l of data.links) {
    links.set(l.from, [...(links.get(l.from) ?? []), l.to]);
    links.set(l.to, [...(links.get(l.to) ?? []), l.from]);
  }
  const mean = (ids: string[]): Vec | null => {
    const ps = ids.map((i) => pos.get(i)).filter((p): p is Vec => !!p);
    if (ps.length === 0) return null;
    return {
      x: ps.reduce((s, p) => s + p.x, 0) / ps.length,
      y: ps.reduce((s, p) => s + p.y, 0) / ps.length,
      z: ps.reduce((s, p) => s + p.z, 0) / ps.length,
    };
  };
  let side = 0;
  for (const n of data.nodes) {
    if (n.kind === "cluster") {
      const m = mean(links.get(n.id) ?? []);
      pos.set(
        n.id,
        m ? { x: m.x, y: m.y + gap * 0.45, z: m.z } : { x: 0, y: 0, z: 0 },
      );
    }
  }
  for (const n of data.nodes) {
    if (n.kind !== "proxy" && n.kind !== "firewall") continue;
    const m = mean(links.get(n.id) ?? []);
    const x = (n.kind === "firewall" ? -1 : 1) * (maxR + 90);
    pos.set(n.id, { x, y: m ? m.y : 0, z: (side++ % 5) * 40 - 80 });
  }
  const planes = layerIds.map((id) => ({
    id,
    label:
      id === ""
        ? noLayerLabel
        : (data.layers.find((l) => l.id === id)?.label ?? id),
    y: yOf.get(id) ?? 0,
    r: radius.get(id) ?? 60,
  }));
  return {
    nodes: data.nodes.map((n) => ({
      ...n,
      p: pos.get(n.id) ?? { x: 0, y: 0, z: 0 },
    })),
    planes,
  };
}

type View = { yaw: number; pitch: number; dist: number };

function project(p: Vec, v: View, w: number, h: number) {
  const cy = Math.cos(v.yaw),
    sy = Math.sin(v.yaw);
  const x1 = p.x * cy - p.z * sy;
  const z1 = p.x * sy + p.z * cy;
  const cp = Math.cos(v.pitch),
    sp = Math.sin(v.pitch);
  const y2 = p.y * cp - z1 * sp;
  const z2 = p.y * sp + z1 * cp;
  const depth = z2 + v.dist;
  const f = (Math.min(w, h) * 0.9) / Math.max(depth, 1);
  return { x: w / 2 + x1 * f, y: h / 2 - y2 * f, s: f, depth };
}

export function Map3DCanvas({
  data,
  showDevices,
  onlyProblems,
  search,
  rotate,
  noLayerLabel,
  selected,
  onSelect,
}: {
  data: MonMap3D;
  showDevices: boolean;
  onlyProblems: boolean;
  search: string;
  rotate: boolean;
  noLayerLabel: string;
  selected: string | null;
  onSelect: (n: Placed | null) => void;
}) {
  const canvas = useRef<HTMLCanvasElement>(null);
  const view = useRef<View>({ yaw: 0.6, pitch: 0.45, dist: 900 });
  const hover = useRef<string | null>(null);
  const projRef = useRef(new Map<string, ReturnType<typeof project>>());
  const drawRef = useRef<() => void>(() => {});
  const { nodes, planes } = useMemo(
    () => layout(data, noLayerLabel),
    [data, noLayerLabel],
  );
  const visible = useMemo(() => {
    const keep = new Set<string>();
    for (const n of nodes) {
      if (n.kind === "device" && !showDevices) continue;
      keep.add(n.id);
    }
    return keep;
  }, [nodes, showDevices]);
  const byId = useMemo(() => new Map(nodes.map((n) => [n.id, n])), [nodes]);
  const needle = search.trim().toLowerCase();
  const matches = (n: Placed) =>
    needle !== "" &&
    (n.label.toLowerCase().includes(needle) ||
      n.address.toLowerCase().includes(needle));

  // Zoom out far enough to see everything at the start.
  useEffect(() => {
    const extent = Math.max(
      ...nodes.map((n) => Math.hypot(n.p.x, n.p.y, n.p.z)),
      200,
    );
    view.current.dist = extent * 2.2;
  }, [nodes]);

  useEffect(() => {
    const c = canvas.current;
    if (!c) return;
    let raf = 0;
    let last = performance.now();
    const draw = () => {
      const dpr = window.devicePixelRatio || 1;
      const w = c.clientWidth,
        h = c.clientHeight;
      if (c.width !== Math.round(w * dpr) || c.height !== Math.round(h * dpr)) {
        c.width = Math.round(w * dpr);
        c.height = Math.round(h * dpr);
      }
      const g = c.getContext("2d");
      if (!g) return;
      g.setTransform(dpr, 0, 0, dpr, 0, 0);
      g.clearRect(0, 0, w, h);
      const text = getComputedStyle(c).color;
      const v = view.current;

      // Planes: a ring of 48 points per network.
      for (const pl of planes) {
        g.beginPath();
        for (let i = 0; i <= 48; i++) {
          const a = (i / 48) * Math.PI * 2;
          const q = project(
            { x: pl.r * Math.cos(a), y: pl.y, z: pl.r * Math.sin(a) },
            v,
            w,
            h,
          );
          if (i === 0) g.moveTo(q.x, q.y);
          else g.lineTo(q.x, q.y);
        }
        g.fillStyle = "rgba(100,116,139,0.07)";
        g.strokeStyle = "rgba(100,116,139,0.35)";
        g.fill();
        g.stroke();
        const q = project({ x: pl.r, y: pl.y, z: 0 }, v, w, h);
        g.fillStyle = text;
        g.globalAlpha = 0.8;
        g.font = "12px system-ui, sans-serif";
        g.fillText(pl.label, q.x + 6, q.y);
        g.globalAlpha = 1;
      }

      const proj = new Map<string, ReturnType<typeof project>>();
      for (const n of nodes) {
        if (visible.has(n.id)) proj.set(n.id, project(n.p, v, w, h));
      }
      const dim = (n: Placed) =>
        (onlyProblems && n.severity < 0 && n.kind !== "network") ||
        (needle !== "" && !matches(n) && n.kind !== "network");

      // Links.
      g.lineWidth = 1;
      for (const l of data.links) {
        const a = proj.get(l.from),
          b = proj.get(l.to);
        if (!a || !b) continue;
        const na = byId.get(l.from)!,
          nb = byId.get(l.to)!;
        const bad = Math.max(na.severity, nb.severity);
        g.strokeStyle =
          l.kind === "cluster"
            ? "rgba(167,139,250,0.55)"
            : l.kind === "gateway"
              ? "rgba(249,115,22,0.5)"
              : l.kind === "proxy"
                ? "rgba(56,189,248,0.5)"
                : "rgba(100,116,139,0.25)";
        if (dim(na) && dim(nb)) g.globalAlpha = 0.15;
        else if (bad >= 2 && l.kind === "member")
          g.strokeStyle = "rgba(239,68,68,0.45)";
        g.beginPath();
        g.moveTo(a.x, a.y);
        g.lineTo(b.x, b.y);
        g.stroke();
        g.globalAlpha = 1;
      }

      // Nodes, far to near.
      const order = [...proj.entries()].sort((a, b) => b[1].depth - a[1].depth);
      for (const [id, q] of order) {
        const n = byId.get(id)!;
        const r = Math.max(1.5, nodeSize(n) * q.s);
        g.globalAlpha = dim(n) ? 0.18 : 1;
        g.beginPath();
        g.arc(q.x, q.y, r, 0, Math.PI * 2);
        g.fillStyle = nodeColor(n);
        if (n.enabled) g.fill();
        g.strokeStyle = n.enabled ? "rgba(15,23,42,0.35)" : nodeColor(n);
        g.lineWidth = n.enabled ? 0.8 : 2;
        g.stroke();
        if (id === selected || id === hover.current || matches(n)) {
          g.beginPath();
          g.arc(q.x, q.y, r + 4, 0, Math.PI * 2);
          g.strokeStyle = "#0ea5e9";
          g.lineWidth = 2;
          g.stroke();
        }
        const label =
          id === selected ||
          id === hover.current ||
          matches(n) ||
          (n.kind !== "device" &&
            n.kind !== "network" &&
            (n.severity >= 2 || q.s > 1.1)) ||
          n.kind === "cluster" ||
          n.kind === "firewall" ||
          n.kind === "proxy";
        if (label && !dim(n)) {
          g.fillStyle = text;
          g.font = "11px system-ui, sans-serif";
          g.fillText(n.label, q.x + r + 3, q.y + 3);
        }
        g.globalAlpha = 1;
      }
      projRef.current = proj;
    };

    const loop = (now: number) => {
      if (rotate) {
        view.current.yaw += ((now - last) / 1000) * 0.15;
      }
      last = now;
      draw();
      if (rotate) raf = requestAnimationFrame(loop);
    };
    raf = requestAnimationFrame(loop);
    const onResize = () => draw();
    window.addEventListener("resize", onResize);
    // Redraw on demand when not rotating.
    drawRef.current = draw;
    // Zoom with the wheel without scrolling the page (React's wheel
    // handler is passive).
    const onWheel = (e: WheelEvent) => {
      e.preventDefault();
      view.current.dist = Math.max(
        150,
        Math.min(20000, view.current.dist * Math.exp(e.deltaY * 0.001)),
      );
      draw();
    };
    c.addEventListener("wheel", onWheel, { passive: false });
    return () => {
      cancelAnimationFrame(raf);
      window.removeEventListener("resize", onResize);
      c.removeEventListener("wheel", onWheel);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [
    nodes,
    planes,
    visible,
    onlyProblems,
    needle,
    rotate,
    selected,
    data.links,
    byId,
  ]);

  const redraw = () => drawRef.current();

  const pick = (ex: number, ey: number): Placed | null => {
    const c = canvas.current;
    if (!c) return null;
    const rect = c.getBoundingClientRect();
    const x = ex - rect.left,
      y = ey - rect.top;
    let best: Placed | null = null;
    let bestD = Infinity;
    for (const [id, q] of projRef.current) {
      const n = byId.get(id)!;
      const r = Math.max(6, nodeSize(n) * q.s + 3);
      const d = Math.hypot(q.x - x, q.y - y);
      if (d <= r && q.depth < bestD) {
        best = n;
        bestD = q.depth;
      }
    }
    return best;
  };

  const drag = useRef<{ x: number; y: number; moved: boolean } | null>(null);
  return (
    <canvas
      ref={canvas}
      role="img"
      aria-label="3D"
      className="h-[70vh] min-h-[420px] w-full cursor-grab touch-none text-slate-700 active:cursor-grabbing dark:text-slate-200"
      onPointerDown={(e) => {
        drag.current = { x: e.clientX, y: e.clientY, moved: false };
        e.currentTarget.setPointerCapture(e.pointerId);
      }}
      onPointerMove={(e) => {
        const d = drag.current;
        if (d) {
          const dx = e.clientX - d.x,
            dy = e.clientY - d.y;
          if (Math.abs(dx) + Math.abs(dy) > 2) d.moved = true;
          view.current.yaw += dx * 0.008;
          view.current.pitch = Math.max(
            -1.45,
            Math.min(1.45, view.current.pitch + dy * 0.008),
          );
          d.x = e.clientX;
          d.y = e.clientY;
          redraw();
          return;
        }
        const n = pick(e.clientX, e.clientY);
        const id = n?.id ?? null;
        if (id !== hover.current) {
          hover.current = id;
          e.currentTarget.title = n
            ? `${n.label}${n.address ? ` · ${n.address}` : ""}${n.detail ? ` · ${n.detail}` : ""}`
            : "";
          redraw();
        }
      }}
      onPointerUp={(e) => {
        const d = drag.current;
        drag.current = null;
        if (d && !d.moved) {
          onSelect(pick(e.clientX, e.clientY));
        }
      }}
    />
  );
}
