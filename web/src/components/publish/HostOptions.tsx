"use client";

import { useState } from "react";
import { ActionModal } from "@/components/publish/ActionModal";
import { Badge, Button, Field, Input, Select } from "@/components/ui";
import type { PublishHost, PublishHostOptions } from "@/lib/publish";
import { tr } from "@/lib/tr";

// HostOptions: the NPM options of one publication (gzip, upload size,
// time-outs, own network only, security headers). ClusterForge writes them
// in a marked block of its own in Advanced; a directive set by hand in the
// own Advanced stays as it is and is shown here. Applying goes through the
// plan (with the diff), the copy of NPM, nginx -t and the sync to every NPM
// node.

const PRESETS: Record<string, PublishHostOptions> = {
  default: { gzip: true, security_headers: true },
  uploads: { gzip: true, security_headers: true, max_body: "0", read_timeout: 600, send_timeout: 600 },
  media: { security_headers: true, max_body: "0", read_timeout: 3600, send_timeout: 3600 },
  internal: { gzip: true, security_headers: true, allow_only: ["10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"] },
  fail_fast: { gzip: true, connect_timeout: 2 },
};

function presetLabel(k: string): string {
  switch (k) {
    case "default":
      return tr("c.publish.hostoptions.preset_default");
    case "uploads":
      return tr("c.publish.hostoptions.preset_uploads");
    case "media":
      return tr("c.publish.hostoptions.preset_media");
    case "internal":
      return tr("c.publish.hostoptions.preset_internal");
    default:
      return tr("c.publish.hostoptions.preset_fail_fast");
  }
}

type Form = {
  gzip: boolean;
  maxBody: string;
  connect: string;
  read: string;
  send: string;
  allow: string;
  headers: boolean;
  frames: string;
  permissions: string;
};

function toForm(o: PublishHostOptions | undefined): Form {
  return {
    gzip: !!o?.gzip,
    maxBody: o?.max_body ?? "",
    connect: o?.connect_timeout ? String(o.connect_timeout) : "",
    read: o?.read_timeout ? String(o.read_timeout) : "",
    send: o?.send_timeout ? String(o.send_timeout) : "",
    allow: (o?.allow_only ?? []).join("\n"),
    headers: !!o?.security_headers,
    frames: o?.frame_ancestors ?? "",
    permissions: o?.permissions ?? "",
  };
}

function toOptions(f: Form): PublishHostOptions {
  const o: PublishHostOptions = {};
  if (f.gzip) o.gzip = true;
  if (f.maxBody.trim()) o.max_body = f.maxBody.trim();
  if (Number(f.connect) > 0) o.connect_timeout = Number(f.connect);
  if (Number(f.read) > 0) o.read_timeout = Number(f.read);
  if (Number(f.send) > 0) o.send_timeout = Number(f.send);
  const nets = f.allow.split(/[\s,]+/).filter(Boolean);
  if (nets.length) o.allow_only = nets;
  if (f.headers) o.security_headers = true;
  if (f.frames.trim()) o.frame_ancestors = f.frames.trim();
  if (f.permissions.trim()) o.permissions = f.permissions.trim();
  return o;
}

export function HostOptions({ host }: { host: PublishHost }) {
  const [f, setF] = useState<Form>(() => toForm(host.options));
  const [preset, setPreset] = useState("");
  const [apply, setApply] = useState(false);
  const set = <K extends keyof Form>(k: K, v: Form[K]) => setF((x) => ({ ...x, [k]: v }));
  const want = toOptions(f);
  const dirty = JSON.stringify(want) !== JSON.stringify(toOptions(toForm(host.options)));
  const manual = Object.entries(host.manual_options ?? {});
  if (apply) {
    return (
      <ActionModal
        title={tr("c.publish.hostoptions.titel_op", { v: host.domains[0] })}
        action={{ action: "options", hosts: [host.id], options: want }}
        onClose={() => setApply(false)}
      />
    );
  }
  const num = (k: "connect" | "read" | "send", label: string, max: number) => (
    <Field label={label} htmlFor={`ho-${k}`}>
      <Input id={`ho-${k}`} type="number" min={0} max={max} inputMode="numeric" value={f[k]} placeholder={tr("c.publish.hostoptions.standaard")} onChange={(e) => set(k, e.target.value)} />
    </Field>
  );
  return (
    <div className="space-y-3 rounded border border-slate-200 p-3 dark:border-slate-800">
      <div className="flex flex-wrap items-center gap-2">
        <p className="text-sm font-medium">{tr("c.publish.hostoptions.titel")}</p>
        {host.options ? <Badge tone="green">{tr("c.publish.hostoptions.actief")}</Badge> : <Badge>{tr("c.publish.hostoptions.niet_gezet")}</Badge>}
      </div>
      <p className="text-xs text-slate-500">{tr("c.publish.hostoptions.uitleg")}</p>
      <Field label={tr("c.publish.hostoptions.voorinstelling")} htmlFor="ho-preset">
        <Select
          id="ho-preset"
          value={preset}
          onChange={(e) => {
            setPreset(e.target.value);
            if (PRESETS[e.target.value]) setF(toForm(PRESETS[e.target.value]));
          }}
        >
          <option value="">{tr("c.publish.hostoptions.kies")}</option>
          {Object.keys(PRESETS).map((k) => (
            <option key={k} value={k}>
              {presetLabel(k)}
            </option>
          ))}
        </Select>
      </Field>
      <div className="flex flex-wrap gap-x-5 gap-y-2 text-sm">
        <label className="flex items-center gap-1">
          <input type="checkbox" checked={f.gzip} onChange={(e) => set("gzip", e.target.checked)} />
          {tr("c.publish.hostoptions.gzip")}
        </label>
        <label className="flex items-center gap-1">
          <input type="checkbox" checked={f.headers} onChange={(e) => set("headers", e.target.checked)} />
          {tr("c.publish.hostoptions.headers")}
        </label>
      </div>
      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <Field label={tr("c.publish.hostoptions.max_body")} htmlFor="ho-body">
          <Input id="ho-body" value={f.maxBody} placeholder="50m" onChange={(e) => set("maxBody", e.target.value)} />
        </Field>
        {num("connect", tr("c.publish.hostoptions.connect"), 75)}
        {num("read", tr("c.publish.hostoptions.read"), 86400)}
        {num("send", tr("c.publish.hostoptions.send"), 86400)}
      </div>
      <Field label={tr("c.publish.hostoptions.allow")} htmlFor="ho-allow">
        <textarea
          id="ho-allow"
          rows={2}
          className="w-full rounded border border-slate-300 bg-white p-2 font-mono text-xs dark:border-slate-700 dark:bg-slate-900"
          value={f.allow}
          placeholder="10.0.0.0/8"
          onChange={(e) => set("allow", e.target.value)}
        />
      </Field>
      <p className="text-xs text-slate-500">{tr("c.publish.hostoptions.allow_uitleg")}</p>
      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <Field label={tr("c.publish.hostoptions.frames")} htmlFor="ho-frames">
          <Input id="ho-frames" value={f.frames} placeholder="'self'" onChange={(e) => set("frames", e.target.value)} />
        </Field>
        <Field label="Permissions-Policy" htmlFor="ho-perm">
          <Input id="ho-perm" value={f.permissions} placeholder="camera=(), microphone=()" onChange={(e) => set("permissions", e.target.value)} />
        </Field>
      </div>
      {manual.length > 0 && (
        <div className="space-y-1">
          <p className="text-xs font-medium">{tr("c.publish.hostoptions.met_de_hand")}</p>
          <ul className="space-y-1 text-xs">
            {manual.map(([k, v]) => (
              <li key={k} className="font-mono break-all">
                {k} {v}
              </li>
            ))}
          </ul>
        </div>
      )}
      <Button variant="secondary" disabled={!dirty} onClick={() => setApply(true)}>
        {tr("c.publish.hostoptions.voorbeeld")}
      </Button>
    </div>
  );
}
