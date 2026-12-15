"use client";

import { useMemo, useState, type ReactNode } from "react";
import { Modal } from "@/components/Modal";
import { formatBytes } from "@/components/inventory/bits";
import { useCallRunner } from "@/components/pve/bits";
import { Alert, Button, Field, Input, Select, Textarea } from "@/components/ui";
import { usePveGet, type Datacenter, type PveResource } from "@/lib/pve";
import { tr } from "@/lib/tr";

// Een nieuwe VM of CT, los van een ClusterForge-cluster (fase 26 M2).

export type NodeStorage = { storage: string; type: string; avail?: number; total?: number; content?: string; active?: number };
type Volume = { volid: string; size?: number; format?: string };

const tagRe = /^[a-z0-9_][a-z0-9_.+-]{0,63}$/;

// checkAddress controleert een vast adres: geldig, met prefix, en niet op de
// eerste drie adressen van het subnet (gateway en firewalls).
export function checkAddress(cidr: string, gw: string): string | null {
  const m = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})\/(\d{1,2})$/.exec(cidr.trim());
  if (!m || m.slice(1, 5).some((x) => Number(x) > 255)) return tr("c.pve.createguest.geef_een_adres_met_prefix");
  const bits = Number(m[5]);
  if (bits < 8 || bits > 30) return tr("c.pve.createguest.de_prefix_moet_tussen_8");
  const ip = m.slice(1, 5).reduce((a, x) => a * 256 + Number(x), 0);
  const mask = bits === 0 ? 0 : (0xffffffff << (32 - bits)) >>> 0;
  const host = ip - ((ip & mask) >>> 0);
  if (host <= 3) return tr("c.pve.createguest.de_eerste_drie_adressen_van");
  if (gw && !/^\d{1,3}(\.\d{1,3}){3}$/.test(gw.trim())) return tr("c.pve.createguest.de_gateway_is_geen_ipv4");
  return null;
}

// firstHost geeft de gateway die bij een adres hoort: het eerste adres.
export function firstHost(cidr: string): string {
  const m = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})\/(\d{1,2})$/.exec(cidr.trim());
  if (!m) return "";
  const bits = Number(m[5]);
  const ip = m.slice(1, 5).reduce((a, x) => a * 256 + Number(x), 0);
  const mask = (0xffffffff << (32 - bits)) >>> 0;
  const g = ((ip & mask) >>> 0) + 1;
  return [g >>> 24, (g >>> 16) & 255, (g >>> 8) & 255, g & 255].join(".");
}

export function useNodeBits(dc: string, node: string) {
  const bridges = usePveGet<{ iface: string }[]>(dc, `/nodes/${node}/network`, { params: { type: "any_bridge" }, enabled: !!node, refetch: false });
  const storages = usePveGet<NodeStorage[]>(dc, `/nodes/${node}/storage`, { params: { enabled: "1" }, enabled: !!node, refetch: false });
  const nextid = usePveGet<string | number>(dc, "/cluster/nextid", { refetch: false });
  return { bridges: bridges.data ?? [], storages: storages.data ?? [], nextid: nextid.data };
}

export const holds = (s: NodeStorage, c: string) => (s.content ?? "").split(",").includes(c);

export function VolumePicker({ dc, node, storages, content, value, onChange, id, empty }: {
  dc: string;
  node: string;
  storages: NodeStorage[];
  content: string;
  value: string;
  onChange: (v: string) => void;
  id: string;
  empty: string;
}) {
  const [st, setSt] = useState("");
  const options = storages.filter((s) => holds(s, content));
  const store = st || options[0]?.storage || "";
  const vols = usePveGet<Volume[]>(dc, `/nodes/${node}/storage/${store}/content`, { params: { content }, enabled: !!node && !!store, refetch: false });
  return (
    <div className="grid gap-2 sm:grid-cols-[10rem_1fr]">
      <Select aria-label={tr("common.storage")} value={store} onChange={(e) => setSt(e.target.value)}>
        {options.length === 0 && <option value="">{tr("c.pve.createguest.geen_storage")}</option>}
        {options.map((s) => (
          <option key={s.storage}>{s.storage}</option>
        ))}
      </Select>
      <Select id={id} value={value} onChange={(e) => onChange(e.target.value)}>
        <option value="">{(vols.data ?? []).length === 0 ? empty : tr("common.kies_2")}</option>
        {(vols.data ?? []).map((v) => (
          <option key={v.volid} value={v.volid}>
            {v.volid.replace(/^[^:]+:(iso|vztmpl|import)\//, "")}
            {v.size ? ` (${formatBytes(v.size)})` : ""}
          </option>
        ))}
      </Select>
    </div>
  );
}

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <fieldset className="space-y-3 border-t border-slate-200 pt-3 dark:border-slate-800">
      <legend className="pr-2 text-sm font-semibold">{title}</legend>
      {children}
    </fieldset>
  );
}

function NetFields({ bridges, bridge, setBridge, vlan, setVlan, ip, setIP, gw, setGW, dhcpLabel }: {
  bridges: { iface: string }[];
  bridge: string;
  setBridge: (v: string) => void;
  vlan: string;
  setVlan: (v: string) => void;
  ip: string;
  setIP: (v: string) => void;
  gw: string;
  setGW: (v: string) => void;
  dhcpLabel: string;
}) {
  return (
    <div className="grid gap-3 sm:grid-cols-2">
      <Field label={tr("common.bridge")} htmlFor="cg-br">
        <Select id="cg-br" value={bridge} onChange={(e) => setBridge(e.target.value)}>
          {bridges.map((b) => (
            <option key={b.iface}>{b.iface}</option>
          ))}
        </Select>
      </Field>
      <Field label="VLAN" htmlFor="cg-vlan" hint={tr("c.pve.createguest.leeg_geen_tag")}>
        <Input id="cg-vlan" inputMode="numeric" value={vlan} onChange={(e) => setVlan(e.target.value.replace(/\D/g, ""))} />
      </Field>
      <Field label={tr("common.adres")} htmlFor="cg-ip" hint={dhcpLabel}>
        <Input id="cg-ip" value={ip} onChange={(e) => setIP(e.target.value)} placeholder="192.168.20.11/24" />
      </Field>
      <Field label={tr("common.gateway")} htmlFor="cg-gw" hint={tr("c.pve.createguest.leeg_het_eerste_adres_van")}>
        <Input id="cg-gw" value={gw} onChange={(e) => setGW(e.target.value)} placeholder={ip ? firstHost(ip) : ""} />
      </Field>
    </div>
  );
}

function useCommon(dc: Datacenter, nodes: string[]) {
  const [node, setNode] = useState(nodes[0] ?? "");
  const bits = useNodeBits(dc.id, node);
  const [typedVmid, setVmid] = useState<string | null>(null);
  const vmid = typedVmid ?? (bits.nextid !== undefined ? String(bits.nextid) : "");
  const [bridge, setBridge] = useState("");
  const br = bridge || bits.bridges[0]?.iface || "vmbr0";
  return { node, setNode, bits, vmid, setVmid, bridge: br, setBridge };
}

export function CreateVMDialog({ dc, nodes, onClose, used }: { dc: Datacenter; nodes: string[]; storages: PveResource[]; used: PveResource[]; onClose: () => void }) {
  const c = useCommon(dc, nodes);
  const { run, pending, banner } = useCallRunner(dc.id);
  const [name, setName] = useState("");
  const [mode, setMode] = useState<"iso" | "cloud" | "empty">("iso");
  const [iso, setIso] = useState("");
  const [image, setImage] = useState("");
  const [ostype, setOstype] = useState("l26");
  const [cores, setCores] = useState("2");
  const [cpu, setCpu] = useState("host");
  const [mem, setMem] = useState("2048");
  const [balloon, setBalloon] = useState("");
  const [uefi, setUefi] = useState(false);
  const [disk, setDisk] = useState("");
  const [size, setSize] = useState("32");
  const [vlan, setVlan] = useState("");
  const [ip, setIP] = useState("");
  const [gw, setGW] = useState("");
  const [ciuser, setCiuser] = useState("debian");
  const [cipass, setCipass] = useState("");
  const [keys, setKeys] = useState("");
  const [dns, setDns] = useState("");
  const [tags, setTags] = useState("");
  const [onboot, setOnboot] = useState(true);
  const [start, setStart] = useState(true);
  const diskStores = c.bits.storages.filter((s) => holds(s, "images"));
  const store = disk || diskStores[0]?.storage || "";
  const tagList = tags.split(/[\s,;]+/).filter(Boolean);
  const idTaken = used.some((g) => String(g.vmid) === c.vmid.trim());
  const errs: string[] = [];
  if (!/^[1-9]\d{2,8}$/.test(c.vmid.trim())) errs.push(tr("c.pve.createguest.het_vmid_is_een_getal"));
  else if (idTaken) errs.push(tr("c.pve.createguest.vmid_is_al_in_gebruik", { vmid: c.vmid }));
  if (!/^[a-zA-Z0-9]([a-zA-Z0-9.-]{0,61}[a-zA-Z0-9])?$/.test(name)) errs.push(tr("c.pve.createguest.geef_een_naam_letters_cijfers"));
  if (mode === "iso" && !iso) errs.push(tr("c.pve.createguest.kies_een_iso"));
  if (mode === "cloud" && !image) errs.push(tr("c.pve.createguest.kies_een_cloud_image_storage"));
  if (!store) errs.push(tr("c.pve.createguest.geen_storage_voor_schijven_op"));
  if (ip) {
    const e = checkAddress(ip, gw);
    if (e) errs.push(e);
  }
  if (tagList.some((t) => !tagRe.test(t))) errs.push(tr("c.pve.createguest.een_tag_heeft_kleine_letters"));

  const submit = async () => {
    const p: Record<string, string> = {
      vmid: c.vmid.trim(),
      name,
      ostype,
      cores,
      sockets: "1",
      cpu,
      memory: mem,
      scsihw: "virtio-scsi-single",
      agent: "1",
      onboot: onboot ? "1" : "0",
      net0: `virtio,bridge=${c.bridge}${vlan ? `,tag=${vlan}` : ""}`,
    };
    if (balloon) p.balloon = balloon;
    if (uefi) {
      p.bios = "ovmf";
      p.machine = "q35";
      p.efidisk0 = `${store}:1,efitype=4m,pre-enrolled-keys=${ostype.startsWith("win") ? "1" : "0"}`;
    }
    if (mode === "cloud") {
      p.scsi0 = `${store}:0,import-from=${image},iothread=1,discard=on`;
      p.ide2 = `${store}:cloudinit`;
      p.boot = "order=scsi0";
      p.serial0 = "socket";
      p.vga = "serial0";
      if (ciuser) p.ciuser = ciuser;
      if (cipass) p.cipassword = cipass;
      if (keys.trim()) p.sshkeys = encodeURIComponent(keys.trim() + "\n");
      p.ipconfig0 = ip ? `ip=${ip.trim()},gw=${gw.trim() || firstHost(ip)}` : "ip=dhcp";
      if (dns.trim()) p.nameserver = dns.trim();
    } else {
      p.scsi0 = `${store}:${size},iothread=1,discard=on`;
      if (mode === "iso") {
        p.ide2 = `${iso},media=cdrom`;
        p.boot = "order=scsi0;ide2;net0";
      }
    }
    if (tagList.length) p.tags = tagList.join(";");
    if (start) p.start = "1";
    if (await run({ method: "create", path: `/nodes/${c.node}/qemu`, params: p })) onClose();
  };

  return (
    <Modal title={tr("c.pve.createguest.vm_maken")} onClose={onClose} wide>
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault();
          if (errs.length === 0) void submit();
        }}
      >
        {banner}
        <div className="grid gap-3 sm:grid-cols-3">
          <Field label={tr("common.host")} htmlFor="vm-node">
            <Select id="vm-node" value={c.node} onChange={(e) => c.setNode(e.target.value)}>
              {nodes.map((n) => (
                <option key={n}>{n}</option>
              ))}
            </Select>
          </Field>
          <Field label="VMID" htmlFor="vm-id">
            <Input id="vm-id" inputMode="numeric" value={c.vmid} onChange={(e) => c.setVmid(e.target.value)} />
          </Field>
          <Field label={tr("common.naam")} htmlFor="vm-name">
            <Input id="vm-name" value={name} onChange={(e) => setName(e.target.value)} placeholder="docker-01" />
          </Field>
        </div>
        <Section title={tr("c.pve.createguest.besturingssysteem")}>
          <div className="flex flex-wrap gap-4 text-sm">
            {(
              [
                ["iso", tr("c.pve.createguest.installeren_van_een_iso")],
                ["cloud", tr("c.pve.createguest.cloud_image_met_cloud_init")],
                ["empty", tr("c.pve.creategest.lege_schijf")],
              ] as const
            ).map(([k, l]) => (
              <label key={k} className="inline-flex items-center gap-1.5">
                <input type="radio" name="vm-mode" checked={mode === k} onChange={() => setMode(k)} />
                {l}
              </label>
            ))}
          </div>
          {mode === "iso" && (
            <Field label="ISO" htmlFor="vm-iso">
              <VolumePicker dc={dc.id} node={c.node} storages={c.bits.storages} content="iso" value={iso} onChange={setIso} id="vm-iso" empty={tr("c.pve.createguest.geen_iso_s_download_er")} />
            </Field>
          )}
          {mode === "cloud" && (
            <Field label={tr("c.pve.createguest.cloud_image")} htmlFor="vm-img" hint={tr("c.pve.createguest.een_qcow2_of_img_op")}>
              <VolumePicker dc={dc.id} node={c.node} storages={c.bits.storages} content="import" value={image} onChange={setImage} id="vm-img" empty={tr("c.pve.createguest.geen_images_download_er_een")} />
            </Field>
          )}
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={tr("common.soort")} htmlFor="vm-os">
              <Select id="vm-os" value={ostype} onChange={(e) => setOstype(e.target.value)}>
                <option value="l26">{tr("common.linux")}</option>
                <option value="win11">{tr("c.pve.createguest.windows_11_2022_2025")}</option>
                <option value="win10">{tr("c.pve.createguest.windows_10_2016_2019")}</option>
                <option value="other">{tr("c.pve.createguest.iets_anders")}</option>
              </Select>
            </Field>
            <label className="flex items-end gap-2 pb-2 text-sm">
              <input type="checkbox" checked={uefi} onChange={(e) => setUefi(e.target.checked)} />
              {tr("c.pve.createguest.uefi_ovmf_q35_nodig_voor")}</label>
          </div>
        </Section>
        <Section title={tr("common.hardware")}>
          <div className="grid gap-3 sm:grid-cols-4">
            <Field label={tr("c.pve.createguest.cores")} htmlFor="vm-cores">
              <Input id="vm-cores" inputMode="numeric" value={cores} onChange={(e) => setCores(e.target.value.replace(/\D/g, ""))} />
            </Field>
            <Field label={tr("c.pve.createguest.cpu_type")} htmlFor="vm-cpu" hint={tr("c.pve.createguest.cpu_type_hint")}>
              <Select id="vm-cpu" value={cpu} onChange={(e) => setCpu(e.target.value)}>
                <option>host</option>
                <option>x86-64-v2-AES</option>
                <option>x86-64-v3</option>
              </Select>
            </Field>
            <Field label={tr("c.pve.createguest.geheugen_mb")} htmlFor="vm-mem">
              <Input id="vm-mem" inputMode="numeric" value={mem} onChange={(e) => setMem(e.target.value.replace(/\D/g, ""))} />
            </Field>
            <Field label={tr("c.pve.createguest.minimum_ballooning")} htmlFor="vm-bal" hint={tr("c.pve.createguest.leeg_zelfde_als_geheugen")}>
              <Input id="vm-bal" inputMode="numeric" value={balloon} onChange={(e) => setBalloon(e.target.value.replace(/\D/g, ""))} />
            </Field>
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={tr("c.pve.createguest.schijf_op")} htmlFor="vm-st">
              <Select id="vm-st" value={store} onChange={(e) => setDisk(e.target.value)}>
                {diskStores.map((s) => (
                  <option key={s.storage} value={s.storage}>
                    {s.storage} ({s.type}{s.avail ? tr("common.f.komma_vrij", { v: formatBytes(s.avail) }) : ""})
                  </option>
                ))}
              </Select>
            </Field>
            {mode !== "cloud" ? (
              <Field label={tr("c.pve.createguest.grootte_gb")} htmlFor="vm-size">
                <Input id="vm-size" inputMode="numeric" value={size} onChange={(e) => setSize(e.target.value.replace(/\D/g, ""))} />
              </Field>
            ) : (
              <p className="self-end pb-2 text-xs text-slate-500">{tr("c.pve.createguest.de_schijf_krijgt_de_grootte")}</p>
            )}
          </div>
        </Section>
        <Section title={tr("common.netwerk")}>
          <NetFields
            bridges={c.bits.bridges}
            bridge={c.bridge}
            setBridge={c.setBridge}
            vlan={vlan}
            setVlan={setVlan}
            ip={ip}
            setIP={setIP}
            gw={gw}
            setGW={setGW}
            dhcpLabel={mode === "cloud" ? tr("c.pve.createguest.leeg_dhcp_via_cloud_init") : tr("c.pve.createguest.alleen_voor_cloud_init_anders")}
          />
        </Section>
        {mode === "cloud" && (
          <Section title={tr("common.cloud_init")}>
            <div className="grid gap-3 sm:grid-cols-3">
              <Field label={tr("common.gebruiker")} htmlFor="vm-ciu">
                <Input id="vm-ciu" value={ciuser} onChange={(e) => setCiuser(e.target.value)} />
              </Field>
              <Field label={tr("common.wachtwoord")} htmlFor="vm-cip" hint={tr("c.pve.createguest.gaat_versleuteld_naar_de_host")}>
                <Input id="vm-cip" type="password" autoComplete="new-password" value={cipass} onChange={(e) => setCipass(e.target.value)} />
              </Field>
              <Field label="DNS" htmlFor="vm-dns" hint={tr("c.pve.createguest.leeg_die_van_de_host")}>
                <Input id="vm-dns" value={dns} onChange={(e) => setDns(e.target.value)} placeholder="192.168.10.1" />
              </Field>
            </div>
            <Field label={tr("common.ssh_sleutels")} htmlFor="vm-keys" hint={tr("c.pve.createguest.een_publieke_sleutel_per_regel")}>
              <Textarea id="vm-keys" rows={3} value={keys} onChange={(e) => setKeys(e.target.value)} className="font-mono text-xs" />
            </Field>
          </Section>
        )}
        <Section title={tr("common.opties")}>
          <Field label={tr("common.tags")} htmlFor="vm-tags">
            <Input id="vm-tags" value={tags} onChange={(e) => setTags(e.target.value)} placeholder={tr("c.pve.createguest.prod_docker")} />
          </Field>
          <div className="flex flex-wrap gap-4 text-sm">
            <label className="inline-flex items-center gap-1.5">
              <input type="checkbox" checked={onboot} onChange={(e) => setOnboot(e.target.checked)} />
              {tr("c.pve.createguest.starten_bij_het_opstarten_van")}</label>
            <label className="inline-flex items-center gap-1.5">
              <input type="checkbox" checked={start} onChange={(e) => setStart(e.target.checked)} />
              {tr("c.pve.createguest.meteen_starten")}</label>
          </div>
        </Section>
        {errs.length > 0 && (
          <Alert kind="info">
            <ul className="list-inside list-disc">
              {errs.map((e) => (
                <li key={e}>{e}</li>
              ))}
            </ul>
          </Alert>
        )}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button type="submit" disabled={pending || errs.length > 0}>
            {tr("c.pve.createguest.vm_maken")}</Button>
        </div>
      </form>
    </Modal>
  );
}

export function CreateCTDialog({ dc, nodes, onClose, used }: { dc: Datacenter; nodes: string[]; storages: PveResource[]; used: PveResource[]; onClose: () => void }) {
  const c = useCommon(dc, nodes);
  const { run, pending, banner } = useCallRunner(dc.id);
  const [hostname, setHostname] = useState("");
  const [tmpl, setTmpl] = useState("");
  const [password, setPassword] = useState("");
  const [keys, setKeys] = useState("");
  const [cores, setCores] = useState("1");
  const [mem, setMem] = useState("1024");
  const [swap, setSwap] = useState("512");
  const [disk, setDisk] = useState("");
  const [size, setSize] = useState("8");
  const [vlan, setVlan] = useState("");
  const [ip, setIP] = useState("");
  const [gw, setGW] = useState("");
  const [dns, setDns] = useState("");
  const [nesting, setNesting] = useState(true);
  const [docker, setDocker] = useState(false);
  const [tags, setTags] = useState("");
  const [onboot, setOnboot] = useState(true);
  const [start, setStart] = useState(true);
  const rootStores = useMemo(() => c.bits.storages.filter((s) => holds(s, "rootdir")), [c.bits.storages]);
  const store = disk || rootStores[0]?.storage || "";
  const tagList = tags.split(/[\s,;]+/).filter(Boolean);
  const errs: string[] = [];
  if (!/^[1-9]\d{2,8}$/.test(c.vmid.trim())) errs.push(tr("c.pve.createguest.het_ctid_is_een_getal"));
  else if (used.some((g) => String(g.vmid) === c.vmid.trim())) errs.push(tr("c.pve.createguest.ctid_is_al_in_gebruik", { vmid: c.vmid }));
  if (!/^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$/.test(hostname)) errs.push(tr("c.pve.createguest.geef_een_hostname_letters_cijfers"));
  if (!tmpl) errs.push(tr("c.pve.createguest.kies_een_containertemplate_download_er"));
  if (!password && !keys.trim()) errs.push(tr("c.pve.createguest.geef_een_wachtwoord_of_een"));
  if (password && password.length < 5) errs.push(tr("c.pve.createguest.het_wachtwoord_heeft_minstens_5"));
  if (!store) errs.push(tr("c.pve.createguest.geen_storage_voor_containers_op"));
  if (ip) {
    const e = checkAddress(ip, gw);
    if (e) errs.push(e);
  }
  if (tagList.some((t) => !tagRe.test(t))) errs.push(tr("c.pve.createguest.een_tag_heeft_kleine_letters"));

  const submit = async () => {
    const net = [`name=eth0`, `bridge=${c.bridge}`];
    if (vlan) net.push(`tag=${vlan}`);
    net.push(ip ? `ip=${ip.trim()}` : "ip=dhcp");
    if (ip) net.push(`gw=${gw.trim() || firstHost(ip)}`);
    const p: Record<string, string> = {
      vmid: c.vmid.trim(),
      hostname,
      ostemplate: tmpl,
      cores,
      memory: mem,
      swap,
      rootfs: `${store}:${size}`,
      net0: net.join(","),
      unprivileged: "1",
      onboot: onboot ? "1" : "0",
    };
    const features = [nesting || docker ? "nesting=1" : "", docker ? "keyctl=1" : ""].filter(Boolean);
    if (features.length) p.features = features.join(",");
    if (password) p.password = password;
    if (keys.trim()) p["ssh-public-keys"] = keys.trim() + "\n";
    if (dns.trim()) p.nameserver = dns.trim();
    if (tagList.length) p.tags = tagList.join(";");
    if (start) p.start = "1";
    if (await run({ method: "create", path: `/nodes/${c.node}/lxc`, params: p })) onClose();
  };

  return (
    <Modal title={tr("common.ct_maken")} onClose={onClose} wide>
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault();
          if (errs.length === 0) void submit();
        }}
      >
        {banner}
        <p className="text-sm text-slate-500">
          {tr("c.pve.createguest.een_losse_ct_voor_een")}</p>
        <div className="grid gap-3 sm:grid-cols-3">
          <Field label={tr("common.host")} htmlFor="ct-node">
            <Select id="ct-node" value={c.node} onChange={(e) => c.setNode(e.target.value)}>
              {nodes.map((n) => (
                <option key={n}>{n}</option>
              ))}
            </Select>
          </Field>
          <Field label="CTID" htmlFor="ct-id">
            <Input id="ct-id" inputMode="numeric" value={c.vmid} onChange={(e) => c.setVmid(e.target.value)} />
          </Field>
          <Field label={tr("common.hostname")} htmlFor="ct-name">
            <Input id="ct-name" value={hostname} onChange={(e) => setHostname(e.target.value)} placeholder="web-01" />
          </Field>
        </div>
        <Field label={tr("c.pve.createguest.containertemplate")} htmlFor="ct-tmpl">
          <VolumePicker dc={dc.id} node={c.node} storages={c.bits.storages} content="vztmpl" value={tmpl} onChange={setTmpl} id="ct-tmpl" empty={tr("c.pve.createguest.geen_templates_op_deze_storage")} />
        </Field>
        <Section title={tr("c.pve.createguest.toegang")}>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={tr("c.pve.createguest.wachtwoord_van_root")} htmlFor="ct-pw" hint={tr("c.pve.createguest.gaat_versleuteld_naar_de_host")}>
              <Input id="ct-pw" type="password" autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} />
            </Field>
            <Field label={tr("common.ssh_sleutels")} htmlFor="ct-keys" hint={tr("c.pve.createguest.een_per_regel")}>
              <Textarea id="ct-keys" rows={2} value={keys} onChange={(e) => setKeys(e.target.value)} className="font-mono text-xs" />
            </Field>
          </div>
        </Section>
        <Section title={tr("common.hardware")}>
          <div className="grid gap-3 sm:grid-cols-3">
            <Field label={tr("c.pve.createguest.cores")} htmlFor="ct-cores">
              <Input id="ct-cores" inputMode="numeric" value={cores} onChange={(e) => setCores(e.target.value.replace(/\D/g, ""))} />
            </Field>
            <Field label={tr("c.pve.createguest.geheugen_mb")} htmlFor="ct-mem">
              <Input id="ct-mem" inputMode="numeric" value={mem} onChange={(e) => setMem(e.target.value.replace(/\D/g, ""))} />
            </Field>
            <Field label={tr("c.pve.createguest.swap_mb")} htmlFor="ct-swap">
              <Input id="ct-swap" inputMode="numeric" value={swap} onChange={(e) => setSwap(e.target.value.replace(/\D/g, ""))} />
            </Field>
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={tr("c.pve.createguest.schijf_op")} htmlFor="ct-st">
              <Select id="ct-st" value={store} onChange={(e) => setDisk(e.target.value)}>
                {rootStores.map((s) => (
                  <option key={s.storage} value={s.storage}>
                    {s.storage} ({s.type}{s.avail ? tr("common.f.komma_vrij", { v: formatBytes(s.avail) }) : ""})
                  </option>
                ))}
              </Select>
            </Field>
            <Field label={tr("c.pve.createguest.grootte_gb")} htmlFor="ct-size">
              <Input id="ct-size" inputMode="numeric" value={size} onChange={(e) => setSize(e.target.value.replace(/\D/g, ""))} />
            </Field>
          </div>
        </Section>
        <Section title={tr("common.netwerk")}>
          <NetFields
            bridges={c.bits.bridges}
            bridge={c.bridge}
            setBridge={c.setBridge}
            vlan={vlan}
            setVlan={setVlan}
            ip={ip}
            setIP={setIP}
            gw={gw}
            setGW={setGW}
            dhcpLabel={tr("c.pve.createguest.leeg_dhcp")}
          />
          <Field label="DNS" htmlFor="ct-dns" hint={tr("c.pve.createguest.leeg_die_van_de_host")}>
            <Input id="ct-dns" value={dns} onChange={(e) => setDns(e.target.value)} placeholder="192.168.10.1" />
          </Field>
        </Section>
        <Section title={tr("common.opties")}>
          <Field label={tr("common.tags")} htmlFor="ct-tags">
            <Input id="ct-tags" value={tags} onChange={(e) => setTags(e.target.value)} />
          </Field>
          <div className="flex flex-wrap gap-4 text-sm">
            <label className="inline-flex items-center gap-1.5">
              <input type="checkbox" checked={nesting} onChange={(e) => setNesting(e.target.checked)} />
              {tr("c.pve.createguest.nesting_systemd_in_nieuwe_debian")}</label>
            <label className="inline-flex items-center gap-1.5">
              <input type="checkbox" checked={docker} onChange={(e) => setDocker(e.target.checked)} />
              {tr("c.pve.createguest.docker_erin_keyctl")}</label>
            <label className="inline-flex items-center gap-1.5">
              <input type="checkbox" checked={onboot} onChange={(e) => setOnboot(e.target.checked)} />
              {tr("c.pve.createguest.starten_bij_het_opstarten_van")}</label>
            <label className="inline-flex items-center gap-1.5">
              <input type="checkbox" checked={start} onChange={(e) => setStart(e.target.checked)} />
              {tr("c.pve.createguest.meteen_starten")}</label>
          </div>
        </Section>
        {errs.length > 0 && (
          <Alert kind="info">
            <ul className="list-inside list-disc">
              {errs.map((e) => (
                <li key={e}>{e}</li>
              ))}
            </ul>
          </Alert>
        )}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button type="submit" disabled={pending || errs.length > 0}>
            {tr("common.ct_maken")}</Button>
        </div>
      </form>
    </Modal>
  );
}
