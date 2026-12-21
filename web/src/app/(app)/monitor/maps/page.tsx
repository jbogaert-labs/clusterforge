"use client";

import { useRef, useState, type PointerEvent } from "react";
import { askConfirm } from "@/components/Confirm";
import { Empty, QueryState } from "@/components/inventory/bits";
import { Modal } from "@/components/Modal";
import { toast } from "@/components/Toast";
import {
  Button,
  Card,
  Field,
  Input,
  PageHeader,
  Select,
} from "@/components/ui";
import { useClusters, useIsAdmin } from "@/lib/inventory";
import {
  type MonMap,
  type MonMapElement,
  type MonMapLink,
  monApi,
  severityLabel,
  useMonHosts,
  useMonMap,
  useMonMaps,
  useMonMutation,
  useMonServices,
} from "@/lib/monitor";
import { tr } from "@/lib/tr";

// Network maps: hosts, clusters, services, other maps and labels on a
// canvas, coloured by their worst open problem. Administrators drag
// elements, add them and link two by clicking them in turn. Follows
// internal/monitor/maps.go.

type Kind = MonMapElement["kind"];

const colour = (sev: number | undefined, missing?: boolean) => {
  if (missing) return "#94a3b8";
  if (sev === undefined || sev < 0) return "#16a34a";
  if (sev >= 4) return "#dc2626";
  if (sev >= 2) return "#d97706";
  if (sev === 1) return "#2563eb";
  return "#64748b";
};

const radius: Record<Kind, number> = {
  host: 18,
  cluster: 28,
  service: 22,
  map: 24,
  label: 0,
};

let seq = 0;
const newID = () => `e${Date.now().toString(36)}${(seq++).toString(36)}`;

export default function MonitorMapsPage() {
  const admin = useIsAdmin();
  const maps = useMonMaps();
  const [current, setCurrent] = useState<string | null>(null);
  const [create, setCreate] = useState(false);
  const list = maps.data ?? [];
  const selected = current ?? list[0]?.id ?? null;
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.monitor.map_title")}
        description={tr("p.monitor.map_desc")}
        actions={
          admin && (
            <Button onClick={() => setCreate(true)}>
              {tr("p.monitor.map_add")}
            </Button>
          )
        }
      />
      <QueryState q={maps}>
        {list.length === 0 ? (
          <Card>
            <Empty>{tr("p.monitor.map_none")}</Empty>
          </Card>
        ) : (
          <div className="space-y-4">
            <div className="flex flex-wrap gap-2">
              {list.map((m) => (
                <Button
                  key={m.id}
                  variant={m.id === selected ? "primary" : "secondary"}
                  onClick={() => setCurrent(m.id)}
                >
                  {m.name}
                </Button>
              ))}
            </div>
            {selected && (
              <MapView
                key={selected}
                id={selected}
                admin={admin}
                onOpen={setCurrent}
                onDeleted={() => setCurrent(null)}
              />
            )}
          </div>
        )}
      </QueryState>
      {create && (
        <CreateModal
          onClose={() => setCreate(false)}
          onCreated={(id) => {
            setCurrent(id);
            setCreate(false);
          }}
        />
      )}
    </div>
  );
}

function CreateModal({
  onClose,
  onCreated,
}: {
  onClose: () => void;
  onCreated: (id: string) => void;
}) {
  const clusters = useClusters();
  const [name, setName] = useState("");
  const [how, setHow] = useState<"empty" | "generate">("generate");
  const [ids, setIds] = useState<string[]>([]);
  const save = useMonMutation(() =>
    how === "empty"
      ? monApi.createMap({ name, elements: [], links: [] })
      : monApi.generateMap({ name, cluster_ids: ids }),
  );
  return (
    <Modal title={tr("p.monitor.map_add")} onClose={onClose}>
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault();
          save.mutate(undefined, {
            onSuccess: (m) => onCreated((m as MonMap).id),
            onError: (err: Error) => toast(err.message, "error"),
          });
        }}
      >
        <Field label={tr("p.monitor.map_name")} htmlFor="map-name">
          <Input
            id="map-name"
            value={name}
            onChange={(e) => setName(e.target.value)}
            required
          />
        </Field>
        <Field label={tr("p.monitor.map_start")} htmlFor="map-how">
          <Select
            id="map-how"
            value={how}
            onChange={(e) => setHow(e.target.value as "empty" | "generate")}
          >
            <option value="generate">{tr("p.monitor.map_generate")}</option>
            <option value="empty">{tr("p.monitor.map_empty")}</option>
          </Select>
        </Field>
        {how === "generate" && (
          <fieldset className="space-y-1">
            <legend className="text-sm font-medium">
              {tr("p.monitor.map_clusters")}
            </legend>
            {(clusters.data ?? []).map((c) => (
              <label key={c.id} className="flex items-center gap-2 text-sm">
                <input
                  type="checkbox"
                  checked={ids.includes(c.id)}
                  onChange={() =>
                    setIds((cur) =>
                      cur.includes(c.id)
                        ? cur.filter((x) => x !== c.id)
                        : [...cur, c.id],
                    )
                  }
                />
                {c.name}
              </label>
            ))}
          </fieldset>
        )}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}
          </Button>
          <Button type="submit" disabled={save.isPending}>
            {tr("common.opslaan")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}

function MapView({
  id,
  admin,
  onOpen,
  onDeleted,
}: {
  id: string;
  admin: boolean;
  onOpen: (id: string) => void;
  onDeleted: () => void;
}) {
  const q = useMonMap(id);
  const [edit, setEdit] = useState<MonMap | null>(null);
  const [linkFrom, setLinkFrom] = useState<string | null>(null);
  const [adding, setAdding] = useState(false);
  const drag = useRef<{ id: string; dx: number; dy: number } | null>(null);
  const svg = useRef<SVGSVGElement>(null);
  const save = useMonMutation((m: MonMap) =>
    monApi.updateMap(m.id, {
      name: m.name,
      description: m.description,
      width: m.width,
      height: m.height,
      elements: m.elements,
      links: m.links,
    }),
  );
  const del = useMonMutation((mid: string) => monApi.deleteMap(mid));
  const map = edit ?? q.data;
  if (!map) return <QueryState q={q}>{null}</QueryState>;
  const byID = new Map(map.elements.map((e) => [e.id, e]));

  const point = (ev: PointerEvent) => {
    const r = svg.current?.getBoundingClientRect();
    if (!r) return { x: 0, y: 0 };
    return {
      x: ((ev.clientX - r.left) / r.width) * map.width,
      y: ((ev.clientY - r.top) / r.height) * map.height,
    };
  };
  const move = (ev: PointerEvent) => {
    if (!edit || !drag.current) return;
    const p = point(ev);
    const d = drag.current;
    setEdit({
      ...edit,
      elements: edit.elements.map((e) =>
        e.id === d.id
          ? {
              ...e,
              x: Math.round(Math.min(Math.max(p.x - d.dx, 0), edit.width)),
              y: Math.round(Math.min(Math.max(p.y - d.dy, 0), edit.height)),
            }
          : e,
      ),
    });
  };
  const clickElement = (e: MonMapElement) => {
    if (!edit) {
      if (e.kind === "map" && e.ref) onOpen(e.ref);
      return;
    }
    if (linkFrom === null) return;
    if (linkFrom === "") {
      setLinkFrom(e.id);
      return;
    }
    if (linkFrom !== e.id) {
      setEdit({
        ...edit,
        links: [
          ...edit.links,
          { from: linkFrom, to: e.id, label: "", follow: true },
        ],
      });
    }
    setLinkFrom(null);
  };
  const removeElement = (eid: string) =>
    edit &&
    setEdit({
      ...edit,
      elements: edit.elements.filter((e) => e.id !== eid),
      links: edit.links.filter((l) => l.from !== eid && l.to !== eid),
    });
  const removeLink = (i: number) =>
    edit && setEdit({ ...edit, links: edit.links.filter((_, j) => j !== i) });

  return (
    <Card>
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
        <div>
          <h2 className="font-semibold">{map.name}</h2>
          {map.description && (
            <p className="text-sm text-slate-500">{map.description}</p>
          )}
        </div>
        {admin && (
          <div className="flex flex-wrap gap-2">
            {edit ? (
              <>
                <Button variant="secondary" onClick={() => setAdding(true)}>
                  {tr("p.monitor.map_add_element")}
                </Button>
                <Button
                  variant={linkFrom !== null ? "primary" : "secondary"}
                  onClick={() => setLinkFrom(linkFrom === null ? "" : null)}
                >
                  {linkFrom === null
                    ? tr("p.monitor.map_link")
                    : tr("p.monitor.map_link_pick")}
                </Button>
                <Button
                  variant="secondary"
                  onClick={() => {
                    setEdit(null);
                    setLinkFrom(null);
                  }}
                >
                  {tr("common.annuleren")}
                </Button>
                <Button
                  disabled={save.isPending}
                  onClick={() =>
                    save.mutate(edit, {
                      onSuccess: () => {
                        toast(tr("p.monitor.map_saved"), "success");
                        setEdit(null);
                        setLinkFrom(null);
                      },
                      onError: (err: Error) => toast(err.message, "error"),
                    })
                  }
                >
                  {tr("common.opslaan")}
                </Button>
              </>
            ) : (
              <>
                <Button variant="secondary" onClick={() => setEdit(map)}>
                  {tr("p.monitor.map_edit")}
                </Button>
                <Button
                  variant="danger"
                  onClick={async () => {
                    if (
                      await askConfirm(
                        tr("p.monitor.map_delete_confirm", { name: map.name }),
                      )
                    )
                      del.mutate(map.id, {
                        onSuccess: onDeleted,
                        onError: (err: Error) => toast(err.message, "error"),
                      });
                  }}
                >
                  {tr("p.monitor.map_delete")}
                </Button>
              </>
            )}
          </div>
        )}
      </div>
      {edit && (
        <p className="mb-2 text-xs text-slate-500">
          {tr("p.monitor.map_edit_hint")}
        </p>
      )}
      <div className="overflow-auto rounded border border-slate-200 dark:border-slate-700">
        <svg
          ref={svg}
          viewBox={`0 0 ${map.width} ${map.height}`}
          width={map.width}
          height={map.height}
          className="max-w-none touch-none bg-white dark:bg-slate-900"
          onPointerMove={move}
          onPointerUp={() => (drag.current = null)}
          onPointerLeave={() => (drag.current = null)}
          role="img"
          aria-label={map.name}
        >
          {map.links.map((l: MonMapLink, i) => {
            const a = byID.get(l.from);
            const b = byID.get(l.to);
            if (!a || !b) return null;
            return (
              <g key={`${l.from}-${l.to}-${i}`}>
                <line
                  x1={a.x}
                  y1={a.y}
                  x2={b.x}
                  y2={b.y}
                  stroke={
                    l.follow && l.severity !== undefined && l.severity >= 0
                      ? colour(l.severity)
                      : "#94a3b8"
                  }
                  strokeWidth={edit ? 4 : 2}
                  onDoubleClick={() => removeLink(i)}
                  className={edit ? "cursor-pointer" : undefined}
                />
                {l.label && (
                  <text
                    x={(a.x + b.x) / 2}
                    y={(a.y + b.y) / 2 - 4}
                    fontSize={11}
                    textAnchor="middle"
                    className="fill-slate-500"
                  >
                    {l.label}
                  </text>
                )}
              </g>
            );
          })}
          {map.elements.map((e) => {
            const st = e.state;
            const name = e.label || st?.name || "";
            const r = radius[e.kind];
            const title =
              e.kind === "label"
                ? name
                : st?.missing
                  ? tr("p.monitor.map_missing")
                  : st && st.problems > 0
                    ? `${name}: ${tr("p.monitor.map_problems", { n: st.problems, sev: severityLabel(st.severity) })}`
                    : `${name}: ${tr("p.monitor.map_ok")}`;
            return (
              <g
                key={e.id}
                transform={`translate(${e.x},${e.y})`}
                className={
                  edit || e.kind === "map" ? "cursor-pointer" : undefined
                }
                onPointerDown={(ev) => {
                  if (!edit || linkFrom !== null) return;
                  const p = point(ev);
                  drag.current = { id: e.id, dx: p.x - e.x, dy: p.y - e.y };
                }}
                onClick={() => clickElement(e)}
                onDoubleClick={() => edit && removeElement(e.id)}
              >
                <title>{title}</title>
                {e.kind !== "label" &&
                  (e.kind === "cluster" || e.kind === "map" ? (
                    <rect
                      x={-r}
                      y={-r * 0.7}
                      width={r * 2}
                      height={r * 1.4}
                      rx={6}
                      fill={colour(edit ? -1 : st?.severity, st?.missing)}
                      stroke={linkFrom === e.id ? "#0f172a" : "white"}
                      strokeWidth={2}
                    />
                  ) : (
                    <circle
                      r={r}
                      fill={colour(edit ? -1 : st?.severity, st?.missing)}
                      stroke={linkFrom === e.id ? "#0f172a" : "white"}
                      strokeWidth={2}
                    />
                  ))}
                {e.kind !== "label" && st && st.problems > 0 && !edit && (
                  <text
                    y={4}
                    fontSize={11}
                    textAnchor="middle"
                    fill="white"
                    fontWeight={600}
                  >
                    {st.problems}
                  </text>
                )}
                <text
                  y={e.kind === "label" ? 4 : r + 14}
                  fontSize={e.kind === "label" ? 14 : 12}
                  textAnchor="middle"
                  className="fill-slate-700 dark:fill-slate-200"
                  fontWeight={e.kind === "label" ? 600 : 400}
                >
                  {name}
                </text>
              </g>
            );
          })}
        </svg>
      </div>
      {adding && edit && (
        <AddElement
          onClose={() => setAdding(false)}
          onAdd={(el) => {
            setEdit({
              ...edit,
              elements: [
                ...edit.elements,
                {
                  ...el,
                  id: newID(),
                  x: Math.round(edit.width / 2),
                  y: Math.round(edit.height / 2),
                },
              ],
            });
            setAdding(false);
          }}
        />
      )}
    </Card>
  );
}

function AddElement({
  onClose,
  onAdd,
}: {
  onClose: () => void;
  onAdd: (e: Pick<MonMapElement, "kind" | "ref" | "label">) => void;
}) {
  const hosts = useMonHosts();
  const clusters = useClusters();
  const services = useMonServices();
  const maps = useMonMaps();
  const [kind, setKind] = useState<Kind>("host");
  const [ref, setRef] = useState("");
  const [label, setLabel] = useState("");
  const options: { id: string; name: string }[] =
    kind === "host"
      ? (hosts.data ?? []).map((h) => ({ id: h.id, name: h.name }))
      : kind === "cluster"
        ? (clusters.data ?? []).map((c) => ({ id: c.id, name: c.name }))
        : kind === "service"
          ? (services.data ?? []).map((s) => ({ id: s.id, name: s.name }))
          : kind === "map"
            ? (maps.data ?? []).map((m) => ({ id: m.id, name: m.name }))
            : [];
  return (
    <Modal title={tr("p.monitor.map_add_element")} onClose={onClose}>
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault();
          onAdd({
            kind,
            ref: kind === "label" ? null : ref || null,
            label,
          });
        }}
      >
        <Field label={tr("p.monitor.map_kind")} htmlFor="el-kind">
          <Select
            id="el-kind"
            value={kind}
            onChange={(e) => {
              setKind(e.target.value as Kind);
              setRef("");
            }}
          >
            {(["host", "cluster", "service", "map", "label"] as Kind[]).map(
              (k) => (
                <option key={k} value={k}>
                  {tr(`p.monitor.map_kind_${k}`)}
                </option>
              ),
            )}
          </Select>
        </Field>
        {kind !== "label" && (
          <Field label={tr("p.monitor.map_ref")} htmlFor="el-ref">
            <Select
              id="el-ref"
              value={ref}
              onChange={(e) => setRef(e.target.value)}
              required
            >
              <option value="" />
              {options.map((o) => (
                <option key={o.id} value={o.id}>
                  {o.name}
                </option>
              ))}
            </Select>
          </Field>
        )}
        <Field
          label={tr("p.monitor.map_label")}
          htmlFor="el-label"
          hint={kind === "label" ? undefined : tr("p.monitor.map_label_hint")}
        >
          <Input
            id="el-label"
            value={label}
            onChange={(e) => setLabel(e.target.value)}
            required={kind === "label"}
          />
        </Field>
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}
          </Button>
          <Button type="submit">{tr("p.monitor.map_add_element")}</Button>
        </div>
      </form>
    </Modal>
  );
}
