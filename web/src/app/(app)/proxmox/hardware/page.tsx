"use client";

import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { Suspense, useState } from "react";
import { Modal } from "@/components/Modal";
import { Empty, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { DatacenterGate, TypedConfirm, useCallRunner } from "@/components/pve/bits";
import { Check } from "@/components/pve/guest/common";
import { isGPU, passable, pciFit } from "@/components/pve/guest/Passthrough";
import { Alert, Badge, Button, Card, cx, Field, Input, PageHeader, Select } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import { pveHostAction, usePveHardware, type Datacenter, type PveHardware } from "@/lib/pve";
import { useQueryClient } from "@tanstack/react-query";
import { tr } from "@/lib/tr";

// Hardware van één Proxmox-host (fase 26): PCI per IOMMU-groep met of het
// geschikt is voor passthrough, USB, temperaturen en ECC. Passthrough
// instellen zet IOMMU en vfio-pci op de host; daarna vraagt de pagina om een
// herstart.

export default function HardwarePage() {
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("common.hardware")}
        description={tr("p.proxmox.hardware.wat_er_in_elke_proxmox")}
      />
      <Suspense>
        <DatacenterGate>{(dc) => <HardwareView key={dc.id} dc={dc} />}</DatacenterGate>
      </Suspense>
    </div>
  );
}

function HardwareView({ dc }: { dc: Datacenter }) {
  const sp = useSearchParams();
  const router = useRouter();
  const hosts = dc.hosts.filter((h) => h.supported);
  const node = hosts.find((h) => h.pve_node === sp.get("node"))?.pve_node ?? hosts[0]?.pve_node ?? "";
  const host = hosts.find((h) => h.pve_node === node);
  const hw = usePveHardware(host?.node_id ?? "", !!host?.online);
  const setNode = (n: string) => router.replace(`/proxmox/hardware?dc=${encodeURIComponent(dc.id)}&node=${encodeURIComponent(n)}`);

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center gap-2 text-sm">
        <label htmlFor="hw-node" className="text-slate-500">
          {tr("common.host")}</label>
        <Select id="hw-node" value={node} onChange={(e) => setNode(e.target.value)} className="w-auto">
          {hosts.map((h) => (
            <option key={h.pve_node} value={h.pve_node}>
              {h.pve_node}
              {!h.online ? " (offline)" : ""}
            </option>
          ))}
        </Select>
      </div>
      {!host ? (
        <Alert>{tr("p.proxmox.hardware.geen_host_met_een_agent")}</Alert>
      ) : !host.online ? (
        <Alert>{tr("p.proxmox.hardware.de_agent_op_is_offline", { pve_node: host.pve_node })}</Alert>
      ) : (
        <QueryState q={hw}>{hw.data && <HostHardware dc={dc} node={node} nodeId={host.node_id} hw={hw.data} />}</QueryState>
      )}
    </div>
  );
}

function HostHardware({ dc, node, nodeId, hw }: { dc: Datacenter; node: string; nodeId: string; hw: PveHardware }) {
  const isAdmin = useIsAdmin();
  const { run, pending, banner } = useCallRunner(dc.id);
  const [dialog, setDialog] = useState<"setup" | "reboot" | null>(null);
  const [selected, setSelected] = useState<Set<string>>(() => new Set((hw.configured.vfio_ids ?? [])));
  const groups = new Map<number, PveHardware["pci"]>();
  for (const d of hw.pci.filter(passable)) {
    const g = groups.get(d.iommu_group) ?? [];
    g.push(d);
    groups.set(d.iommu_group, g);
  }
  const ordered = [...groups.entries()].sort((a, b) => a[0] - b[0]);
  const toggle = (id: string) =>
    setSelected((s) => {
      const n = new Set(s);
      if (n.has(id)) n.delete(id);
      else n.add(id);
      return n;
    });
  const hot = hw.temps.filter((t) => t.c >= (t.high ?? t.crit ?? 90) * 0.95);
  const ecc = hw.edac.reduce((a, e) => ({ ce: a.ce + e.corrected, ue: a.ue + e.uncorrected }), { ce: 0, ue: 0 });

  return (
    <div className="space-y-6">
      {banner}
      {hw.reboot_required && (
        <Alert kind="info">
          <span className="flex flex-wrap items-center justify-between gap-2">
            <span>
              <strong>{tr("p.proxmox.hardware.moet_herstarten", { node })}</strong> {" "}{tr("p.proxmox.hardware.voor_de_nieuwe_instellingen_werken", { reboot_reasons: (hw.reboot_reasons ?? []).join("; ") })}</span>
            {isAdmin && (
              <Button variant="secondary" disabled={pending} onClick={() => setDialog("reboot")}>
                {tr("p.proxmox.hardware.host_herstarten")}</Button>
            )}
          </span>
        </Alert>
      )}

      <div className="grid gap-6 lg:grid-cols-2">
        <Card title={tr("p.proxmox.hardware.passthrough_op_deze_host")}>
          <dl className="grid grid-cols-2 gap-x-6 gap-y-2 text-sm">
            <Item label={tr("p.proxmox.hardware.processor")} value={hw.cpu_model || hw.cpu_vendor} />
            <Item label="IOMMU" value={hw.iommu ? tr("p.proxmox.hardware.aan_groepen", { iommu_groups: hw.iommu_groups }) : tr("common.uit")} tone={hw.iommu ? "green" : "amber"} />
            <Item label={tr("p.proxmox.hardware.opstartlader")} value={hw.boot === "systemd-boot" ? "systemd-boot (/etc/kernel/cmdline)" : tr("p.proxmox.hardware.grub_etc_default_grub")} />
            <Item label="vfio-modules" value={hw.modules.filter((m) => m.startsWith("vfio")).join(", ") || tr("p.proxmox.hardware.niet_geladen")} />
            <Item label={tr("p.proxmox.hardware.vfio_pci_voor_2")} value={(hw.configured.vfio_ids ?? []).join(", ") || tr("common.niets")} />
            <Item label={tr("p.proxmox.hardware.uitgeschakelde_drivers")} value={(hw.configured.blacklist ?? []).join(", ") || tr("common.geen_2")} />
          </dl>
          <p className="mt-3 font-mono text-xs break-all text-slate-500">{hw.cmdline}</p>
          {hw.configured.cmdline && hw.configured.cmdline !== hw.cmdline && (
            <p className="mt-1 font-mono text-xs break-all text-amber-700 dark:text-amber-300">{tr("p.proxmox.hardware.na_herstart", { cmdline: hw.configured.cmdline })}</p>
          )}
          {isAdmin && (
            <div className="mt-4 flex justify-end">
              <Button disabled={pending} onClick={() => setDialog("setup")}>
                {tr("p.proxmox.hardware.passthrough_instellen")}</Button>
            </div>
          )}
        </Card>

        <Card title={tr("p.proxmox.hardware.temperaturen_en_geheugen")}>
          {hot.length > 0 && (
            <div className="mb-3">
              <Alert>{tr("p.proxmox.hardware.heet", { hot: hot.map((t) => `${t.label} ${Math.round(t.c)} °C`).join(", ") })}</Alert>
            </div>
          )}
          {hw.edac.length > 0 ? (
            <p className="mb-3 text-sm">
              ECC:{" "}
              {ecc.ue > 0 ? (
                <Badge tone="red">{tr("p.proxmox.hardware.niet_te_herstellen_fouten", { ue: ecc.ue })}</Badge>
              ) : ecc.ce > 0 ? (
                <Badge tone="amber">{tr("p.proxmox.hardware.herstelde_fouten", { ce: ecc.ce })}</Badge>
              ) : (
                <Badge tone="green">{tr("p.proxmox.hardware.geen_fouten")}</Badge>
              )}
            </p>
          ) : (
            <p className="mb-3 text-sm text-slate-500">{tr("p.proxmox.hardware.geen_ecc_gegevens_geen_ecc")}</p>
          )}
          {hw.temps.length === 0 ? (
            <Empty>{tr("p.proxmox.hardware.geen_temperatuursensoren_gevonden")}</Empty>
          ) : (
            <ul className="grid gap-x-6 gap-y-1 text-sm sm:grid-cols-2">
              {hw.temps.map((t, i) => (
                <li key={`${t.chip}-${t.label}-${i}`} className="flex justify-between gap-2">
                  <span className="truncate text-slate-600 dark:text-slate-300" title={t.chip}>
                    {t.label}
                  </span>
                  <span className={cx("tabular-nums", hot.includes(t) && "font-semibold text-red-700 dark:text-red-300")}>{Math.round(t.c)} °C</span>
                </li>
              ))}
            </ul>
          )}
        </Card>
      </div>

      <Card title={tr("p.proxmox.hardware.pci_apparaten_per_iommu_groep")}>
        <p className="mb-3 text-sm text-slate-500">
          {tr("p.proxmox.hardware.een_vm_krijgt_altijd_een")}</p>
        <div className="relative -mx-4 overflow-x-auto sm:mx-0">
          <table className={tableClass}>
            <thead>
              <tr>
                <th className={`${thClass} relative`}>
                  <span className="sr-only">{tr("p.proxmox.hardware.vfio")}</span>
                </th>
                <th className={thClass}>{tr("common.groep")}</th>
                <th className={thClass}>{tr("common.adres")}</th>
                <th className={thClass}>{tr("common.apparaat")}</th>
                <th className={thClass}>ID</th>
                <th className={thClass}>{tr("common.driver")}</th>
                <th className={thClass}>{tr("p.proxmox.hardware.geschikt")}</th>
              </tr>
            </thead>
            <tbody>
              {ordered.map(([g, devs]) =>
                devs.map((d, i) => {
                  const id = `${d.vendor}:${d.device}`;
                  const fit = pciFit(d, hw);
                  return (
                    <tr key={d.address} className={cx(i === 0 && "border-t border-slate-200 dark:border-slate-700")}>
                      <td className={tdClass}>
                        {isAdmin && !d.host_use && (
                          <input type="checkbox" aria-label={tr("p.proxmox.hardware.vfio_pci_voor", { id })} checked={selected.has(id)} onChange={() => toggle(id)} />
                        )}
                      </td>
                      <td className={tdClass + " tabular-nums"}>{i === 0 ? (g >= 0 ? g : "–") : ""}</td>
                      <td className={tdClass + " font-mono text-xs whitespace-nowrap"}>{d.address}</td>
                      <td className={tdClass}>
                        {d.device_name ?? d.class_name ?? d.class}
                        <span className="block text-xs text-slate-500">
                          {[d.vendor_name, d.class_name, d.mdev && "vGPU/SR-IOV"].filter(Boolean).join(" · ")}
                        </span>
                      </td>
                      <td className={tdClass + " font-mono text-xs whitespace-nowrap"}>{id}</td>
                      <td className={tdClass + " font-mono text-xs"}>{d.driver ?? "–"}</td>
                      <td className={tdClass}>
                        <Badge tone={fit.tone}>{fit.text}</Badge>
                      </td>
                    </tr>
                  );
                }),
              )}
            </tbody>
          </table>
        </div>
      </Card>

      <Card title={tr("p.proxmox.hardware.usb_apparaten")}>
        {hw.usb.length === 0 ? (
          <Empty>{tr("p.proxmox.hardware.geen_usb_apparaten")}</Empty>
        ) : (
          <div className="relative -mx-4 overflow-x-auto sm:mx-0">
            <table className={tableClass}>
              <thead>
                <tr>
                  <th className={thClass}>{tr("common.poort")}</th>
                  <th className={thClass}>{tr("common.apparaat")}</th>
                  <th className={thClass}>ID</th>
                  <th className={thClass}>{tr("p.proxmox.hardware.snelheid")}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {hw.usb.map((u) => (
                  <tr key={`${u.bus}-${u.port}`}>
                    <td className={tdClass + " font-mono text-xs"}>
                      {u.bus}-{u.port}
                    </td>
                    <td className={tdClass}>
                      {u.name ?? tr("common.onbekend_2")}
                      {u.manufacturer && <span className="block text-xs text-slate-500">{u.manufacturer}</span>}
                    </td>
                    <td className={tdClass + " font-mono text-xs"}>
                      {u.vendor}:{u.product}
                    </td>
                    <td className={tdClass + " text-xs"}>{u.speed ? `${u.speed} Mbit/s` : "–"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>

      {dialog === "setup" && <SetupDialog node={node} nodeId={nodeId} hw={hw} selected={[...selected]} onClose={() => setDialog(null)} />}
      {dialog === "reboot" && (
        <TypedConfirm
          title={tr("common.f.herstarten", { name: node })}
          expect={node}
          confirmLabel={tr("common.herstarten")}
          pending={pending}
          onClose={() => setDialog(null)}
          onConfirm={(typed) =>
            void run({ method: "create", path: `/nodes/${node}/status`, params: { command: "reboot" }, confirm: typed }).then((ok) => ok && setDialog(null))
          }
        >
          <p>{tr("p.proxmox.hardware.alle_gasten_op_stoppen_tijdens", { node })}</p>
        </TypedConfirm>
      )}
      <p className="text-xs text-slate-500">
        {tr("p.proxmox.hardware.onderhoud_en_herstarten_van_hosts")}{" "}<Link href={`/proxmox/datacenter?dc=${encodeURIComponent(dc.id)}`} className="underline">{tr("p.proxmox.hardware.datacenter")}</Link>.
      </p>
    </div>
  );
}

function Item({ label, value, tone }: { label: string; value: string; tone?: "green" | "amber" }) {
  return (
    <div className="min-w-0">
      <dt className="text-xs text-slate-500">{label}</dt>
      <dd className={cx("font-medium break-words", tone === "amber" && "text-amber-700 dark:text-amber-300", tone === "green" && "text-emerald-700 dark:text-emerald-300")}>{value}</dd>
    </div>
  );
}

// Drivers die de host loslaat als een kaart naar vfio gaat. Alleen
// voorgesteld als geen ander apparaat van de host ze nog nodig heeft.
const gpuDrivers = ["nouveau", "nvidia", "nvidiafb", "radeon", "amdgpu", "i915", "xe", "snd_hda_intel"];

function SetupDialog({ node, nodeId, hw, selected, onClose }: { node: string; nodeId: string; hw: PveHardware; selected: string[]; onClose: () => void }) {
  const qc = useQueryClient();
  const chosen = hw.pci.filter((d) => selected.includes(`${d.vendor}:${d.device}`));
  const others = hw.pci.filter((d) => !selected.includes(`${d.vendor}:${d.device}`));
  const suggest = [...new Set(chosen.map((d) => d.driver).filter((x): x is string => !!x && x !== "vfio-pci" && gpuDrivers.includes(x)))].filter(
    (drv) => !others.some((o) => o.driver === drv),
  );
  const [iommu, setIommu] = useState(true);
  const [blacklist, setBlacklist] = useState([...new Set([...(hw.configured.blacklist ?? []), ...suggest])].join(", "));
  const [typed, setTyped] = useState("");
  const [state, setState] = useState<{ ok: boolean; text: string } | null>(null);
  const [busy, setBusy] = useState(false);
  const bl = blacklist.split(/[\s,]+/).filter(Boolean);
  const shared = chosen.filter((d) => d.group_size > 1);
  const hostUse = chosen.filter((d) => d.host_use);
  const error = bl.some((b) => !/^[a-z0-9_]{2,32}$/.test(b))
    ? tr("p.proxmox.hardware.drivers_zijn_namen_zoals_nouveau")
    : !iommu && selected.length === 0
      ? tr("p.proxmox.hardware.kies_iommu_of_minstens_een")
      : hostUse.length > 0
        ? tr("p.proxmox.hardware.de_host_gebruikt_zelf_dat", { hostUse: hostUse.map((d) => d.address).join(", "), hostUse2: hostUse.map((d) => d.host_use).join(", ") })
        : null;
  const submit = async () => {
    setBusy(true);
    try {
      const j = await pveHostAction(nodeId, { op: { action: "passthrough", passthrough: { iommu, vfio_ids: selected, blacklist: bl } }, confirm: typed.trim() });
      setState({ ok: true, text: tr("p.proxmox.hardware.taak_gestart_daarna_vraagt_deze", { title: j.title }) });
      qc.invalidateQueries({ queryKey: ["jobs"] });
      setTimeout(() => qc.invalidateQueries({ queryKey: ["pve", "hardware", nodeId] }), 15_000);
    } catch (e) {
      setState({ ok: false, text: e instanceof Error ? e.message : tr("common.mislukt_2") });
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal title={tr("p.proxmox.hardware.passthrough_instellen_op", { node })} onClose={onClose}>
      {state?.ok ? (
        <div className="space-y-4">
          <Alert kind="success">{state.text}</Alert>
          <div className="flex justify-end">
            <Button onClick={onClose}>{tr("common.sluiten")}</Button>
          </div>
        </div>
      ) : (
        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault();
            if (!error && typed.trim() === node) void submit();
          }}
        >
          <Check id="su-iommu" checked={iommu} onChange={setIommu}>
            {tr("p.proxmox.hardware.iommu_aanzetten_op_de_kernelregel")}{hw.cpu_vendor.includes("AMD") ? "iommu=pt" : "intel_iommu=on iommu=pt"}{tr("p.proxmox.hardware.en_de_vfio_modules_laden")}</Check>
          <div className="text-sm">
            <p className="font-medium">{tr("p.proxmox.hardware.vfio_pci_neemt_bij_het")}</p>
            {chosen.length === 0 ? (
              <p className="text-slate-500">{tr("p.proxmox.hardware.niets_vink_apparaten_aan_in")}</p>
            ) : (
              <ul className="mt-1 list-inside list-disc">
                {chosen.map((d) => (
                  <li key={d.address}>
                    <span className="font-mono text-xs">
                      {d.vendor}:{d.device}
                    </span>{" "}
                    {d.device_name ?? d.class_name} {isGPU(d) && <Badge>{tr("p.proxmox.hardware.videokaart")}</Badge>}
                  </li>
                ))}
              </ul>
            )}
          </div>
          {shared.length > 0 && (
            <Alert kind="info">
              {shared.map((d) => d.address).join(", ")} {shared.length === 1 ? tr("p.proxmox.hardware.deelt") : tr("p.proxmox.hardware.delen")} {" "}{tr("p.proxmox.hardware.een_iommu_groep_met_andere")}</Alert>
          )}
          <Field label={tr("p.proxmox.hardware.drivers_uitschakelen")} htmlFor="su-bl" hint={tr("p.proxmox.hardware.met_komma_s_alleen_drivers")}>
            <Input id="su-bl" value={blacklist} onChange={(e) => setBlacklist(e.target.value)} className="font-mono" />
          </Field>
          <p className="text-xs text-slate-500">
            {tr("p.proxmox.hardware.de_agent_past_de_kernelregel")}</p>
          <Field label={tr("p.proxmox.hardware.tik_over_om_te_bevestigen", { node })} htmlFor="su-typed">
            <Input id="su-typed" value={typed} onChange={(e) => setTyped(e.target.value)} autoComplete="off" spellCheck={false} />
          </Field>
          {(error || state) && <Alert>{error ?? state?.text}</Alert>}
          <div className="flex justify-end gap-2">
            <Button type="button" variant="secondary" onClick={onClose}>
              {tr("common.annuleren")}</Button>
            <Button type="submit" variant="danger" disabled={!!error || busy || typed.trim() !== node}>
              {tr("common.instellen")}</Button>
          </div>
        </form>
      )}
    </Modal>
  );
}
