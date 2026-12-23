"use client";

import { useState } from "react";
import { Empty, formatBytes, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { TypedConfirm, useCallRunner } from "@/components/pve/bits";
import { Check, FormModal } from "@/components/pve/guest/common";
import { Alert, Button, Card, Field, Input, Select } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import { storesWith, usePerStorage, usePveGet, type AplTemplate, type Datacenter, type PveResource, type StorageItem } from "@/lib/pve";
import { tr, fmtLocale } from "@/lib/tr";

// ISO's en CT-templates (fase 26 M5): wat er op de opslag staat, downloaden
// van een URL of uit de Proxmox-templatelijst, en weghalen.

type Row = StorageItem & { node: string; storage: string; shared: boolean };

export function MediaView({ dc, res }: { dc: Datacenter; res: PveResource[] }) {
  const isAdmin = useIsAdmin();
  const stores = storesWith(res, ["iso", "vztmpl"]);
  const lists = usePerStorage<StorageItem, Store>(dc.id, stores, {});
  const { run, pending, banner } = useCallRunner(dc.id);
  const [dialog, setDialog] = useState<{ kind: "url" } | { kind: "apl" } | { kind: "delete"; r: Row } | null>(null);
  const [filter, setFilter] = useState("");
  const close = () => setDialog(null);

  const rows: Row[] = lists
    .flatMap((l) =>
      (l.data ?? [])
        .filter((x) => x.content === "iso" || x.content === "vztmpl")
        .map((x) => ({
          ...x,
          node: l.node,
          storage: l.storage,
          shared: l.shared,
        })),
    )
    .filter((r) => !filter || r.volid.toLowerCase().includes(filter.toLowerCase()))
    .sort((a, b) => a.content.localeCompare(b.content) || a.volid.localeCompare(b.volid));
  const errors = lists.filter((l) => l.error);

  return (
    <Card
      title={
        <span className="flex flex-wrap items-center justify-between gap-2">
          <span>{tr("c.pve.media.iso_s_en_ct_templates")}</span>
          {isAdmin && stores.length > 0 && (
            <span className="flex gap-2">
              <Button variant="secondary" disabled={pending} onClick={() => setDialog({ kind: "url" })}>
                {tr("c.pve.media.downloaden_van_url")}
              </Button>
              <Button variant="secondary" disabled={pending} onClick={() => setDialog({ kind: "apl" })}>
                {tr("c.pve.media.ct_template_kiezen")}
              </Button>
            </span>
          )}
        </span>
      }
    >
      <div className="space-y-3">
        {banner}
        {errors.length > 0 && (
          <Alert kind="info">
            {tr("c.pve.media.niet_te_lezen")} {errors.map((e) => tr("c.pve.media.op", { storage: e.storage, node: e.node, error: e.error })).join(", ")}.
          </Alert>
        )}
        {stores.length === 0 ? (
          <Empty>{tr("c.pve.media.geen_opslag_voor_iso_s")}</Empty>
        ) : (
          <>
            <Input
              aria-label={tr("common.zoeken")}
              placeholder={tr("common.zoeken_2")}
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
              className="max-w-xs"
            />
            {rows.length === 0 ? (
              <Empty>{lists.some((l) => l.loading) ? tr("common.laden") : tr("c.pve.media.nog_geen_iso_s_of")}</Empty>
            ) : (
              <div className="relative -mx-4 overflow-x-auto sm:mx-0">
                <table className={tableClass}>
                  <thead>
                    <tr>
                      <th className={thClass}>{tr("common.bestand_2")}</th>
                      <th className={thClass}>{tr("common.soort")}</th>
                      <th className={thClass}>{tr("common.opslag")}</th>
                      <th className={thClass}>{tr("common.grootte")}</th>
                      <th className={thClass}>{tr("c.pve.media.datum")}</th>
                      <th className={`${thClass} relative`}>
                        <span className="sr-only">{tr("common.acties")}</span>
                      </th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                    {rows.map((r) => (
                      <tr key={`${r.node}-${r.volid}`}>
                        <td className={tdClass + " break-all"}>{fileName(r.volid)}</td>
                        <td className={tdClass}>{r.content === "iso" ? "ISO" : tr("c.pve.media.ct_template")}</td>
                        <td className={tdClass}>
                          {r.storage}
                          {!r.shared && <span className="block text-xs text-slate-500">{r.node}</span>}
                        </td>
                        <td className={tdClass + " tabular-nums"}>{formatBytes(r.size)}</td>
                        <td className={tdClass + " whitespace-nowrap"}>{r.ctime ? new Date(r.ctime * 1000).toLocaleDateString(fmtLocale()) : "–"}</td>
                        <td className={tdClass + " text-right"}>
                          {isAdmin && (
                            <Button variant="secondary" disabled={pending} onClick={() => setDialog({ kind: "delete", r })}>
                              {tr("common.weghalen")}
                            </Button>
                          )}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </>
        )}
      </div>
      {dialog?.kind === "url" && <UrlDialog stores={stores} res={res} run={run} pending={pending} onClose={close} />}
      {dialog?.kind === "apl" && <AplDialog dc={dc} stores={storesWith(res, ["vztmpl"])} run={run} pending={pending} onClose={close} />}
      {dialog?.kind === "delete" && (
        <TypedConfirm
          title={tr("common.f.weghalen", { name: fileName(dialog.r.volid) })}
          expect={dialog.r.volid}
          confirmLabel={tr("common.weghalen")}
          pending={pending}
          onClose={close}
          onConfirm={(typed) =>
            void run({
              method: "delete",
              path: `/nodes/${dialog.r.node}/storage/${dialog.r.storage}/content/${dialog.r.volid}`,
              confirm: typed,
            }).then((ok) => ok && close())
          }
        >
          <p className="text-sm">{tr("c.pve.media.een_gast_die_deze_iso")}</p>
        </TypedConfirm>
      )}
    </Card>
  );
}

export const fileName = (volid: string) => volid.replace(/^[^:]+:(iso|vztmpl|images|rootdir|backup|import|snippets)?\/?/, "");

type Runner = ReturnType<typeof useCallRunner>["run"];
type Store = { node: string; storage: string; shared: boolean };

function storeKey(s: Store) {
  return `${s.node}|${s.storage}`;
}

function UrlDialog({ stores, res, run, pending, onClose }: { stores: Store[]; res: PveResource[]; run: Runner; pending: boolean; onClose: () => void }) {
  const [content, setContent] = useState<"iso" | "vztmpl">("iso");
  const fit = stores.filter((s) =>
    res.some((r) => r.type === "storage" && r.storage === s.storage && r.node === s.node && (r.content ?? "").split(",").includes(content)),
  );
  const [store, setStore] = useState("");
  const chosen = fit.find((s) => storeKey(s) === store) ?? fit[0];
  const [url, setUrl] = useState("");
  const [name, setName] = useState("");
  const [algo, setAlgo] = useState("sha256");
  const [sum, setSum] = useState("");
  const [verify, setVerify] = useState(true);
  const guess = (() => {
    try {
      return decodeURIComponent(new URL(url).pathname.split("/").pop() ?? "");
    } catch {
      return "";
    }
  })();
  const filename = name || guess;
  const error = !chosen
    ? tr("c.pve.media.geen_opslag_voor_deze_soort")
    : !/^https?:\/\/\S+$/.test(url)
      ? tr("c.pve.media.geef_een_http_of_https")
      : !/^[\w.+-]+$/.test(filename)
        ? tr("c.pve.media.geef_een_bestandsnaam_letters_cijfers")
        : content === "iso" && !/\.(iso|img)$/i.test(filename)
          ? tr("c.pve.media.een_iso_eindigt_op_iso")
          : content === "vztmpl" && !/\.tar\.(gz|xz|zst)$/i.test(filename)
            ? tr("c.pve.media.een_ct_template_eindigt_op")
            : sum && !/^[0-9a-fA-F]+$/.test(sum.trim())
              ? tr("c.pve.media.de_checksum_is_hexadecimaal")
              : null;
  const submit = () => {
    const p: Record<string, string> = {
      url,
      filename,
      content,
      "verify-certificates": verify ? "1" : "0",
    };
    if (sum.trim())
      Object.assign(p, {
        checksum: sum.trim().toLowerCase(),
        "checksum-algorithm": algo,
      });
    void run({
      method: "create",
      path: `/nodes/${chosen!.node}/storage/${chosen!.storage}/download-url`,
      params: p,
    }).then((ok) => ok && onClose());
  };
  return (
    <FormModal
      title={tr("c.pve.media.downloaden_van_url")}
      onClose={onClose}
      onSubmit={submit}
      submitLabel={tr("common.downloaden")}
      disabled={pending}
      error={error}
      wide
    >
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("common.soort")} htmlFor="md-c">
          <Select id="md-c" value={content} onChange={(e) => setContent(e.target.value as "iso" | "vztmpl")}>
            <option value="iso">ISO</option>
            <option value="vztmpl">{tr("c.pve.media.ct_template")}</option>
          </Select>
        </Field>
        <Field label={tr("c.pve.media.naar_opslag")} htmlFor="md-s">
          <Select id="md-s" value={chosen ? storeKey(chosen) : ""} onChange={(e) => setStore(e.target.value)}>
            {fit.map((s) => (
              <option key={storeKey(s)} value={storeKey(s)}>
                {s.storage}
                {s.shared ? "" : ` (op ${s.node})`}
              </option>
            ))}
          </Select>
        </Field>
      </div>
      <Field label={tr("common.adres")} htmlFor="md-u">
        <Input
          id="md-u"
          value={url}
          onChange={(e) => setUrl(e.target.value.trim())}
          placeholder="https://cdimage.debian.org/…/debian-13.2.0-amd64-netinst.iso"
        />
      </Field>
      <Field label={tr("c.pve.media.bestandsnaam")} htmlFor="md-n" hint={guess ? tr("c.pve.media.leeg_is", { guess }) : undefined}>
        <Input id="md-n" value={name} onChange={(e) => setName(e.target.value.trim())} />
      </Field>
      <div className="grid gap-3 sm:grid-cols-[10rem_1fr]">
        <Field label={tr("c.pve.media.checksum")} htmlFor="md-a">
          <Select id="md-a" value={algo} onChange={(e) => setAlgo(e.target.value)}>
            <option>sha256</option>
            <option>sha512</option>
            <option>sha1</option>
            <option>md5</option>
          </Select>
        </Field>
        <Field label={tr("common.waarde")} htmlFor="md-sum" hint={tr("c.pve.media.optioneel_proxmox_gooit_het_bestand")}>
          <Input id="md-sum" value={sum} onChange={(e) => setSum(e.target.value)} className="font-mono" />
        </Field>
      </div>
      <Check id="md-v" checked={verify} onChange={setVerify}>
        {tr("c.pve.media.certificaat_van_de_server_controleren")}
      </Check>
    </FormModal>
  );
}

function AplDialog({ dc, stores, run, pending, onClose }: { dc: Datacenter; stores: Store[]; run: Runner; pending: boolean; onClose: () => void }) {
  const [store, setStore] = useState("");
  const chosen = stores.find((s) => storeKey(s) === store) ?? stores[0];
  const list = usePveGet<AplTemplate[]>(dc.id, `/nodes/${chosen?.node ?? dc.hosts[0]?.pve_node}/aplinfo`, { refetch: false, enabled: !!chosen });
  const [q, setQ] = useState("");
  const [tpl, setTpl] = useState("");
  const items = (list.data ?? [])
    .filter((t) => !q || `${t.template} ${t.headline ?? ""} ${t.os ?? ""}`.toLowerCase().includes(q.toLowerCase()))
    .sort((a, b) => (a.section ?? "").localeCompare(b.section ?? "") || a.template.localeCompare(b.template));
  const error = !chosen ? tr("c.pve.media.geen_opslag_voor_ct_templates") : !tpl ? tr("c.pve.media.kies_een_template") : null;
  return (
    <FormModal
      title={tr("c.pve.media.ct_template_downloaden")}
      onClose={onClose}
      onSubmit={() =>
        void run({
          method: "create",
          path: `/nodes/${chosen!.node}/aplinfo`,
          params: { storage: chosen!.storage, template: tpl },
        }).then((ok) => ok && onClose())
      }
      submitLabel={tr("common.downloaden")}
      disabled={pending}
      error={error}
      wide
    >
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("c.pve.media.naar_opslag")} htmlFor="apl-s">
          <Select id="apl-s" value={chosen ? storeKey(chosen) : ""} onChange={(e) => setStore(e.target.value)}>
            {stores.map((s) => (
              <option key={storeKey(s)} value={storeKey(s)}>
                {s.storage}
                {s.shared ? "" : ` (op ${s.node})`}
              </option>
            ))}
          </Select>
        </Field>
        <Field label={tr("common.zoeken")} htmlFor="apl-q">
          <Input id="apl-q" value={q} onChange={(e) => setQ(e.target.value)} placeholder={tr("c.pve.media.debian_ubuntu_alpine")} />
        </Field>
      </div>
      {list.isLoading ? (
        <p className="text-sm text-slate-500">{tr("c.pve.media.lijst_laden")}</p>
      ) : list.isError ? (
        <Alert kind="error">{tr("c.pve.media.de_templatelijst_is_niet_te")}</Alert>
      ) : (
        <ul className="max-h-80 divide-y divide-slate-100 overflow-y-auto rounded border border-slate-200 text-sm dark:divide-slate-800 dark:border-slate-700">
          {items.map((t) => (
            <li key={t.template}>
              <label className="flex cursor-pointer items-start gap-2 px-3 py-2 hover:bg-slate-50 dark:hover:bg-slate-800/50">
                <input type="radio" name="apl" className="mt-1" checked={tpl === t.template} onChange={() => setTpl(t.template)} />
                <span>
                  <span className="font-medium">{t.headline ?? t.package}</span>
                  <span className="block font-mono text-xs text-slate-500">{t.template}</span>
                </span>
              </label>
            </li>
          ))}
        </ul>
      )}
    </FormModal>
  );
}
