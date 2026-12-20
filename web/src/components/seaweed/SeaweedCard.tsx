import { formatBytes, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Badge, Card } from "@/components/ui";
import type { components } from "@/lib/api/schema";
import { tr, fmtLocale } from "@/lib/tr";

type Seaweed = components["schemas"]["SeaweedFacts"];
type Process = Seaweed["processes"][number];

// Lokale filer-stores: de metadata staat dan alleen op deze node.
const localStores = ["leveldb", "leveldb2", "leveldb3", "sqlite", "rocksdb", "badger"];

const replicationHelp: Record<string, string> = {
  "000": tr("c.seaweed.seaweedcard.een_kopie"),
  "001": tr("c.seaweed.seaweedcard.n2_kopieen_op_verschillende_servers"),
  "002": tr("c.seaweed.seaweedcard.n3_kopieen_op_verschillende_servers"),
  "010": tr("c.seaweed.racks"),
  "100": tr("c.seaweed.dcs"),
};

/** Wat er aan SeaweedFS op deze node beter kan, voor een cluster. */
export function seaweedWarnings(s: Seaweed): string[] {
  const out: string[] = [];
  const masters = s.processes.filter((p) => p.role === "master" || p.role === "server");
  const filers = s.processes.filter((p) => p.role === "filer" || (p.role === "server" && p.ports?.filer));
  const replications = new Set<string>();
  masters.forEach((p) => p.default_replication && replications.add(p.default_replication));
  s.master?.layouts?.forEach((l) => replications.add(l.replication));
  Object.keys(s.volume?.replications ?? {}).forEach((r) => replications.add(r));
  if (replications.has("000")) {
    out.push(
      tr("c.seaweed.seaweedcard.replicatie_000_elk_bestand_staat"),
    );
  }
  const peers = Math.max(s.master?.peers?.length ?? 0, ...masters.map((p) => p.peers?.length ?? 0));
  if (masters.length > 0 && peers < 3) {
    out.push(tr("c.seaweed.seaweedcard.een_master_zonder_raft_peers"));
  }
  const dataNodes = s.master?.data_nodes?.length ?? 0;
  if (s.master && dataNodes > 0 && dataNodes < 3) {
    out.push(tr("c.seaweed.seaweedcard.de_master_kent_volume_server", { dataNodes, v: dataNodes === 1 ? "" : "s" }));
  }
  const filerCfg = s.configs?.find((c) => c.kind === "filer");
  const store = filerCfg?.enabled?.[0];
  if (filers.length > 0 && (!store || localStores.includes(store))) {
    out.push(
      tr("c.seaweed.seaweedcard.de_filer_bewaart_zijn_metadata", { v: store ?? tr("c.seaweed.seaweedcard.leveldb2_de_standaard") }),
    );
  }
  for (const p of s.processes) {
    for (const d of p.disks ?? []) {
      if (d.total > 0 && d.free / d.total < 0.1) out.push(tr("c.seaweed.seaweedcard.heeft_nog_maar_vrij", { dir: d.dir, v: formatBytes(d.free) }));
    }
  }
  return out;
}

function owner(p: Process) {
  if (p.container) return `container ${p.container}`;
  if (p.unit) return p.unit;
  return `pid ${p.pid}`;
}

export function SeaweedCard({ seaweed: s }: { seaweed: Seaweed }) {
  const warnings = seaweedWarnings(s);
  return (
    <Card title="SeaweedFS">
      <div className="space-y-4 text-sm">
        <p className="text-slate-600 dark:text-slate-300">
          {s.version ? <>{tr("common.versie")}{" "}<span className="font-mono">{s.version}</span>. </> : null}
          {s.master && (
            <>
              {tr("c.seaweed.seaweedcard.master")}{" "}{s.master.is_leader ? <Badge tone="green">{tr("c.seaweed.seaweedcard.leider")}</Badge> : <Badge tone="slate">{tr("c.seaweed.seaweedcard.volger")}</Badge>}
              {s.master.leader && <span className="text-slate-500"> {" "}{tr("c.seaweed.seaweedcard.leider_2", { leader: s.master.leader })}</span>}
              {(s.master.peers?.length ?? 0) > 0 && <span className="text-slate-500"> {" "}{tr("c.seaweed.seaweedcard.peers", { peers: s.master.peers!.join(", ") })}</span>}
              {". "}
            </>
          )}
          {s.volume && (
            <>
              {tr("c.seaweed.seaweedcard.volume_server_volumes", { volumes: s.volume.volumes, formatBytes: formatBytes(s.volume.bytes) })}{" "}{s.volume.files.toLocaleString(fmtLocale())} {" "}{tr("common.bestanden_2")}{(s.volume.read_only ?? 0) > 0 && <> ({s.volume.read_only} {" "}{tr("c.seaweed.seaweedcard.alleen_lezen")}</>}
              {Object.keys(s.volume.replications ?? {}).length > 0 && (
                <>
                  {" "}{tr("c.seaweed.seaweedcard.replicatie")}{" "}
                  {Object.entries(s.volume.replications!)
                    .map(([r, n]) => `${r} (${n})`)
                    .join(", ")}
                </>
              )}
              {(s.volume.collections?.length ?? 0) > 0 && <> {" "}{tr("c.seaweed.seaweedcard.collecties", { collections: s.volume.collections!.join(", ") })}</>}.
            </>
          )}
        </p>

        {warnings.length > 0 && (
          <ul className="space-y-1 rounded-md bg-amber-50 px-3 py-2 text-amber-900 dark:bg-amber-950 dark:text-amber-200">
            {warnings.map((w) => (
              <li key={w}>{w}</li>
            ))}
          </ul>
        )}

        <div className="overflow-x-auto">
          <table className={tableClass}>
            <thead className="border-b border-slate-200 dark:border-slate-800">
              <tr>
                <th className={thClass}>{tr("common.rol")}</th>
                <th className={thClass}>{tr("c.seaweed.seaweedcard.poorten")}</th>
                <th className={thClass}>{tr("common.instellingen")}</th>
                <th className={thClass}>{tr("c.seaweed.seaweedcard.mappen")}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
              {s.processes.map((p) => (
                <tr key={`${p.role}-${p.pid}`}>
                  <td className={tdClass}>
                    {p.role}
                    <div className="text-[11px] text-slate-500 dark:text-slate-400">{owner(p)}</div>
                  </td>
                  <td className={`${tdClass} tabular-nums`}>
                    {Object.entries(p.ports ?? {})
                      .map(([k, v]) => `${k} ${v}`)
                      .join(", ") || "–"}
                  </td>
                  <td className={tdClass}>
                    <div className="space-y-0.5 text-xs">
                      {p.default_replication && (
                        <div>
                          {tr("c.seaweed.seaweedcard.replicatie_2")}{" "}<span className="font-mono">{p.default_replication}</span>
                          {replicationHelp[p.default_replication] && (
                            <span className="text-slate-500"> ({replicationHelp[p.default_replication]})</span>
                          )}
                        </div>
                      )}
                      {(p.peers?.length ?? 0) > 0 && <div>{tr("c.seaweed.seaweedcard.peers_2", { peers: p.peers!.join(", ") })}</div>}
                      {(p.masters?.length ?? 0) > 0 && <div>{tr("c.seaweed.seaweedcard.masters", { masters: p.masters!.join(", ") })}</div>}
                      {p.ip && <div>{tr("c.seaweed.seaweedcard.ip", { ip: p.ip })}</div>}
                      {(p.data_center || p.rack) && (
                        <div>
                          {p.data_center && `dc ${p.data_center}`} {p.rack && `rack ${p.rack}`}
                        </div>
                      )}
                      <details>
                        <summary className="cursor-pointer text-slate-500">{tr("c.seaweed.seaweedcard.commandoregel")}</summary>
                        <code className="block break-all text-[11px]">weed {p.args.join(" ")}</code>
                      </details>
                    </div>
                  </td>
                  <td className={tdClass}>
                    {[...(p.dirs ?? []), ...(p.meta_dir ? [p.meta_dir] : [])].map((d) => {
                      const disk = p.disks?.find((x) => x.dir === d);
                      return (
                        <div key={d} className="text-xs">
                          <span className="font-mono">{d}</span>
                          {disk && (
                            <span className="text-slate-500">
                              {" "}
                              {tr("c.seaweed.seaweedcard.vrij_van", { formatBytes: formatBytes(disk.free), formatBytes2: formatBytes(disk.total) })}</span>
                          )}
                        </div>
                      );
                    })}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>

        {s.master && (s.master.data_nodes?.length ?? 0) > 0 && (
          <div>
            <h4 className="mb-1 text-xs font-semibold uppercase text-slate-500">{tr("c.seaweed.seaweedcard.volume_servers_volgens_de_master")}</h4>
            <ul className="space-y-0.5 text-xs">
              {s.master.data_nodes!.map((n) => (
                <li key={n.url}>
                  <span className="font-mono">{n.url}</span>{" "}
                  <span className="text-slate-500">
                    {tr("c.seaweed.seaweedcard.volumes", { volumes: n.volumes, max: n.max, v: n.data_center ? ` · ${n.data_center}` : "", v2: n.rack ? ` / ${n.rack}` : "" })}</span>
                </li>
              ))}
            </ul>
          </div>
        )}

        {(s.configs?.length ?? 0) > 0 && (
          <div>
            <h4 className="mb-1 text-xs font-semibold uppercase text-slate-500">{tr("c.seaweed.seaweedcard.configuratie")}</h4>
            <ul className="space-y-0.5 text-xs">
              {s.configs!.map((c) => (
                <li key={`${c.container ?? ""}${c.path}`}>
                  <span className="font-mono">{c.path}</span>
                  {c.container && <span className="text-slate-500"> {" "}{tr("c.seaweed.seaweedcard.container", { container: c.container })}</span>}
                  {(c.enabled?.length ?? 0) > 0 && <span> {" "}{tr("c.seaweed.seaweedcard.aan", { enabled: c.enabled!.join(", ") })}</span>}
                  {c.kind === "security" && <span> · JWT {c.jwt ? tr("c.seaweed.seaweedcard.aan_2") : tr("common.uit")}</span>}
                </li>
              ))}
            </ul>
          </div>
        )}
        <p className="text-xs text-slate-500">{tr("c.seaweed.seaweedcard.wachtwoorden_en_sleutels_uit_de")}</p>
      </div>
    </Card>
  );
}
