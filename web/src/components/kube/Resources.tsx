"use client";

import type { ReactNode } from "react";
import { EventList, KubeError, Learn, ObjectLink, Term } from "@/components/kube/Kube";
import { Empty, formatBytes, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Badge, Card, cx, Select } from "@/components/ui";
import {
  age,
  kubectl,
  nsFlag,
  objectHelp,
  refOf,
  serviceTypeHelp,
  useKubeConfig,
  useKubeEvents,
  useKubeLearning,
  useKubeNetwork,
  useKubeObjects,
  useKubeResources,
  useKubeStorage,
  type KubeResourceType,
} from "@/lib/kube";
import { tr } from "@/lib/tr";

type TabProps = { id: string; namespace: string; system: boolean };

function Table({ children }: { children: ReactNode }) {
  return (
    <div className="overflow-x-auto rounded-lg border border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900">
      <table className={tableClass}>{children}</table>
    </div>
  );
}

function Name({ id, kind, namespace, name }: { id: string; kind: string; namespace: string; name: string }) {
  return (
    <>
      <div className="font-medium break-all">
        <ObjectLink clusterId={id} objRef={refOf(kind, namespace, name)}>
          {name}
        </ObjectLink>
      </div>
      {namespace && <div className="text-xs text-slate-500">{namespace}</div>}
    </>
  );
}

function Outside({ href }: { href: string }) {
  return (
    <a href={href} target="_blank" rel="noreferrer" className="break-all text-brand-700 hover:underline dark:text-sky-300">
      {href}
    </a>
  );
}

export function NetworkTab({ id, namespace, system }: TabProps) {
  const net = useKubeNetwork(id, namespace, system);
  const d = net.data;
  return (
    <div className="space-y-4">
      <Learn commands={[kubectl(`get services,ingresses ${nsFlag(namespace)}`), kubectl("get endpointslices -A")]}>
        <p>
          {tr("c.kube.resources.pods_komen_en_gaan_en")}{" "}<strong>{tr("c.kube.resources.service")}</strong> {" "}{tr("c.kube.resources.geeft_een_groep_pods_daarom")}{" "}<code>web.demo.svc.cluster.local</code>{tr("c.kube.resources.hij_kiest_de_pods_op")}</p>
        <p>
          {tr("c.kube.resources.een")}{" "}<strong>{tr("c.kube.resources.ingress")}</strong> {" "}{tr("c.kube.resources.brengt_webverkeer_van_buiten_naar")}</p>
      </Learn>
      {net.isError && <KubeError error={net.error} />}
      {d && (
        <>
          <Card title={tr("common.services")}>
            {d.services.length === 0 ? (
              <Empty>{tr("c.kube.resources.geen_services")}{namespace ? ` in ${namespace}` : ""}.</Empty>
            ) : (
              <Table>
                <thead className="border-b border-slate-200 dark:border-slate-800">
                  <tr>
                    <th className={thClass}>{tr("c.kube.resources.service")}</th>
                    <th className={thClass}>{tr("common.soort")}</th>
                    <th className={thClass}>{tr("c.kube.resources.intern_adres")}</th>
                    <th className={thClass}>{tr("common.poorten")}</th>
                    <th className={thClass}>{tr("c.kube.resources.van_buiten")}</th>
                    <th className={`${thClass} text-right`}>{tr("common.pods")}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {d.services.map((s) => (
                    <tr key={`${s.namespace}/${s.name}`}>
                      <td className={tdClass}>
                        <Name id={id} kind="Service" namespace={s.namespace} name={s.name} />
                      </td>
                      <td className={tdClass}>
                        <Term help={serviceTypeHelp[s.type] ?? s.type}>{s.type}</Term>
                      </td>
                      <td className={`${tdClass} font-mono text-xs whitespace-nowrap`}>{s.cluster_ip || "–"}</td>
                      <td className={`${tdClass} text-xs`}>
                        {s.ports.map((p) => (
                          <div key={`${p.port}/${p.protocol}`} className="whitespace-nowrap">
                            {p.port}
                            {p.target_port && p.target_port !== String(p.port) && ` → ${p.target_port}`}
                            {p.protocol !== "TCP" && ` ${p.protocol}`}
                            {p.node_port > 0 && <span className="text-slate-500"> {" "}{tr("c.kube.resources.node", { node_port: p.node_port })}</span>}
                          </div>
                        ))}
                      </td>
                      <td className={`${tdClass} text-xs`}>
                        {s.url ? <Outside href={s.url} /> : s.external.length > 0 ? s.external.join(", ") : "–"}
                      </td>
                      <td className={`${tdClass} text-right`}>
                        {Object.keys(s.selector).length === 0 ? (
                          <span className="text-slate-500" title={tr("c.kube.resources.zonder_selector_kiest_deze_service")}>
                            –
                          </span>
                        ) : (
                          <span
                            title={Object.entries(s.selector)
                              .map(([k, v]) => `${k}=${v}`)
                              .join(", ")}
                          >
                            <Badge tone={s.pods === 0 ? "red" : "green"}>{s.pods}</Badge>
                          </span>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </Table>
            )}
            {d.services.some((s) => s.pods === 0 && Object.keys(s.selector).length > 0) && (
              <p className="mt-3 text-xs text-red-700 dark:text-red-300">
                {tr("c.kube.resources.een_service_met_0_pods")}</p>
            )}
          </Card>
          <Card title={tr("c.kube.resources.ingresses")}>
            {d.ingresses.length === 0 ? (
              <Empty>{tr("c.kube.resources.geen_ingresses")}{namespace ? ` in ${namespace}` : ""}.</Empty>
            ) : (
              <Table>
                <thead className="border-b border-slate-200 dark:border-slate-800">
                  <tr>
                    <th className={thClass}>{tr("c.kube.resources.ingress")}</th>
                    <th className={thClass}>{tr("c.kube.resources.webadres")}</th>
                    <th className={thClass}>{tr("common.naar")}</th>
                    <th className={thClass}>{tr("c.kube.resources.bereikbaar_op")}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {d.ingresses.map((i) => (
                    <tr key={`${i.namespace}/${i.name}`}>
                      <td className={tdClass}>
                        <Name id={id} kind="Ingress" namespace={i.namespace} name={i.name} />
                        {i.class && <div className="text-xs text-slate-500">{tr("c.kube.resources.via", { class: i.class })}</div>}
                      </td>
                      <td className={`${tdClass} text-xs`}>
                        {i.rules.map((r) => (
                          <div key={`${r.host}${r.path}`} className="flex flex-wrap items-center gap-1">
                            {r.url ? <Outside href={r.url} /> : `${r.host || "*"}${r.path}`}
                            {r.tls && <Badge tone="green">TLS</Badge>}
                          </div>
                        ))}
                      </td>
                      <td className={`${tdClass} text-xs`}>
                        {i.rules.map((r) => (
                          <div key={`${r.host}${r.path}`}>
                            {r.service ? (
                              <ObjectLink clusterId={id} objRef={refOf(tr("c.kube.resources.service"), i.namespace, r.service)}>
                                {r.service}:{r.port}
                              </ObjectLink>
                            ) : (
                              "–"
                            )}
                          </div>
                        ))}
                      </td>
                      <td className={`${tdClass} font-mono text-xs`}>{i.address.join(", ") || "–"}</td>
                    </tr>
                  ))}
                </tbody>
              </Table>
            )}
          </Card>
        </>
      )}
    </div>
  );
}

export function StorageTab({ id, namespace, system }: TabProps) {
  const st = useKubeStorage(id, namespace, system);
  const d = st.data;
  const tone = (phase: string) => (phase === "Bound" ? "green" : phase === "Pending" ? "amber" : "red");
  return (
    <div className="space-y-4">
      <Learn commands={[kubectl(`get pvc ${nsFlag(namespace)}`), kubectl("get pv"), kubectl("get storageclass")]}>
        <p>
          {tr("c.kube.resources.een_container_verliest_zijn_bestanden")}{" "}<strong>{tr("c.kube.resources.persistentvolumeclaim")}</strong> {" "}{tr("c.kube.resources.pvc_en_kubernetes_bindt_die")}{" "}<strong>{tr("c.kube.resources.persistentvolume")}</strong> (PV).
        </p>
        <p>
          {tr("c.kube.resources.k3s_heeft")}{" "}<strong>{tr("c.kube.resources.local_path")}</strong>{tr("c.kube.resources.een_map_op_de_schijf")}</p>
      </Learn>
      {st.isError && <KubeError error={st.error} />}
      {d && (
        <>
          <Card title={tr("c.kube.resources.claims")}>
            {d.claims.length === 0 ? (
              <Empty>{tr("c.kube.resources.geen_claims")}{namespace ? ` in ${namespace}` : ""}.</Empty>
            ) : (
              <Table>
                <thead className="border-b border-slate-200 dark:border-slate-800">
                  <tr>
                    <th className={thClass}>{tr("c.kube.resources.claim")}</th>
                    <th className={thClass}>{tr("common.status")}</th>
                    <th className={thClass}>{tr("common.grootte")}</th>
                    <th className={thClass}>{tr("c.kube.resources.klasse")}</th>
                    <th className={thClass}>{tr("common.volume")}</th>
                    <th className={thClass}>{tr("common.gebruikt_door")}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {d.claims.map((c) => (
                    <tr key={`${c.namespace}/${c.name}`}>
                      <td className={tdClass}>
                        <Name id={id} kind="PersistentVolumeClaim" namespace={c.namespace} name={c.name} />
                      </td>
                      <td className={tdClass}>
                        <Badge tone={tone(c.phase)}>{c.phase}</Badge>
                      </td>
                      <td className={`${tdClass} whitespace-nowrap`}>{c.bytes > 0 ? formatBytes(c.bytes) : "–"}</td>
                      <td className={tdClass}>{c.class || "–"}</td>
                      <td className={`${tdClass} text-xs break-all`}>
                        {c.volume ? (
                          <ObjectLink clusterId={id} objRef={refOf("PersistentVolume", "", c.volume)}>
                            {c.volume}
                          </ObjectLink>
                        ) : (
                          "–"
                        )}
                      </td>
                      <td className={`${tdClass} text-xs`}>
                        {c.used_by.length === 0
                          ? "–"
                          : c.used_by.map((p) => (
                              <div key={p}>
                                <ObjectLink clusterId={id} objRef={refOf(tr("c.kube.resources.pod"), c.namespace, p)}>
                                  {p}
                                </ObjectLink>
                              </div>
                            ))}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </Table>
            )}
          </Card>
          <Card title={tr("common.volumes")}>
            {d.volumes.length === 0 ? (
              <Empty>{tr("c.kube.resources.geen_volumes")}</Empty>
            ) : (
              <Table>
                <thead className="border-b border-slate-200 dark:border-slate-800">
                  <tr>
                    <th className={thClass}>{tr("common.volume")}</th>
                    <th className={thClass}>{tr("common.status")}</th>
                    <th className={thClass}>{tr("common.grootte")}</th>
                    <th className={thClass}>{tr("c.kube.resources.claim")}</th>
                    <th className={thClass}>{tr("common.op_2")}</th>
                    <th className={thClass}>{tr("c.kube.resources.na_de_claim")}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {d.volumes.map((v) => (
                    <tr key={v.name}>
                      <td className={`${tdClass} break-all`}>
                        <Name id={id} kind="PersistentVolume" namespace="" name={v.name} />
                      </td>
                      <td className={tdClass}>
                        <Badge tone={v.phase === "Bound" ? "green" : v.phase === "Available" ? "slate" : "amber"}>
                          {v.phase}
                        </Badge>
                      </td>
                      <td className={`${tdClass} whitespace-nowrap`}>{formatBytes(v.bytes)}</td>
                      <td className={`${tdClass} text-xs`}>{v.claim || "–"}</td>
                      <td className={`${tdClass} text-xs`}>
                        {v.node ? (
                          <ObjectLink clusterId={id} objRef={refOf(tr("common.node"), "", v.node)}>
                            {v.node}
                          </ObjectLink>
                        ) : (
                          "–"
                        )}
                        {v.path && <div className="font-mono break-all text-slate-500">{v.path}</div>}
                      </td>
                      <td className={tdClass}>
                        <Term
                          help={
                            v.reclaim === "Delete"
                              ? tr("c.kube.resources.delete_verdwijnt_de_claim_dan")
                              : tr("c.kube.resources.retain_het_volume_en_de")
                          }
                        >
                          {v.reclaim}
                        </Term>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </Table>
            )}
          </Card>
          <Card title="StorageClasses">
            {d.classes.length === 0 ? (
              <Empty>{tr("c.kube.resources.geen_storageclasses")}</Empty>
            ) : (
              <Table>
                <thead className="border-b border-slate-200 dark:border-slate-800">
                  <tr>
                    <th className={thClass}>{tr("c.kube.resources.klasse")}</th>
                    <th className={thClass}>{tr("c.kube.resources.maker")}</th>
                    <th className={thClass}>{tr("c.kube.resources.binden")}</th>
                    <th className={thClass}>{tr("c.kube.resources.na_de_claim")}</th>
                    <th className={thClass}>{tr("c.kube.resources.vergroten")}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {d.classes.map((c) => (
                    <tr key={c.name}>
                      <td className={tdClass}>
                        <span className="font-medium">{c.name}</span> {c.default && <Badge tone="blue">{tr("c.kube.resources.standaard")}</Badge>}
                      </td>
                      <td className={`${tdClass} font-mono text-xs`}>{c.provisioner}</td>
                      <td className={tdClass}>
                        <Term
                          help={
                            c.binding === "WaitForFirstConsumer"
                              ? tr("c.kube.resources.het_volume_wordt_pas_gemaakt")
                              : tr("c.kube.resources.het_volume_wordt_meteen_gemaakt")
                          }
                        >
                          {c.binding}
                        </Term>
                      </td>
                      <td className={tdClass}>{c.reclaim}</td>
                      <td className={tdClass}>{c.expansion ? tr("common.ja") : tr("common.nee")}</td>
                    </tr>
                  ))}
                </tbody>
              </Table>
            )}
          </Card>
        </>
      )}
    </div>
  );
}

export function ConfigTab({ id, namespace, system }: TabProps) {
  const cfg = useKubeConfig(id, namespace, system);
  const d = cfg.data;
  return (
    <div className="space-y-4">
      <Learn commands={[kubectl(`get configmaps,secrets ${nsFlag(namespace)}`)]}>
        <p>
          {tr("c.kube.resources.instellingen_horen_niet_in_het")}{" "}<strong>{tr("c.kube.resources.configmap")}</strong> {" "}{tr("c.kube.resources.bewaart_ze_als_sleutels_en")}{" "}<strong>{tr("c.kube.resources.secret")}</strong> {" "}{tr("c.kube.resources.doet_hetzelfde_voor_wachtwoorden_en")}</p>
        <p>
          {tr("c.kube.resources.clusterforge_toont_van_een_secret")}{" "}<code>get secret</code> {" "}{tr("c.kube.resources.mag_leest_ze")}</p>
      </Learn>
      {cfg.isError && <KubeError error={cfg.error} />}
      {d && (
        <>
          <Card title="ConfigMaps">
            {d.config_maps.length === 0 ? (
              <Empty>{tr("c.kube.resources.geen_configmaps")}{namespace ? ` in ${namespace}` : ""}.</Empty>
            ) : (
              <Table>
                <thead className="border-b border-slate-200 dark:border-slate-800">
                  <tr>
                    <th className={thClass}>{tr("c.kube.resources.configmap")}</th>
                    <th className={thClass}>{tr("c.kube.resources.sleutels")}</th>
                    <th className={thClass}>{tr("common.grootte")}</th>
                    <th className={thClass}>{tr("common.leeftijd")}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {d.config_maps.map((m) => (
                    <tr key={`${m.namespace}/${m.name}`}>
                      <td className={tdClass}>
                        <Name id={id} kind="ConfigMap" namespace={m.namespace} name={m.name} />
                      </td>
                      <td className={`${tdClass} font-mono text-xs break-all`}>{m.keys.join(", ") || "–"}</td>
                      <td className={`${tdClass} whitespace-nowrap`}>{formatBytes(m.bytes)}</td>
                      <td className={`${tdClass} text-slate-500`} title={m.created_at}>
                        {age(m.created_at)}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </Table>
            )}
          </Card>
          <Card title={tr("c.kube.resources.secrets")}>
            {d.secrets.length === 0 ? (
              <Empty>{tr("c.kube.resources.geen_secrets")}{namespace ? ` in ${namespace}` : ""}.</Empty>
            ) : (
              <Table>
                <thead className="border-b border-slate-200 dark:border-slate-800">
                  <tr>
                    <th className={thClass}>{tr("c.kube.resources.secret")}</th>
                    <th className={thClass}>{tr("common.soort")}</th>
                    <th className={thClass}>{tr("c.kube.resources.sleutels")}</th>
                    <th className={thClass}>{tr("common.leeftijd")}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {d.secrets.map((s) => (
                    <tr key={`${s.namespace}/${s.name}`}>
                      <td className={tdClass}>
                        <Name id={id} kind="Secret" namespace={s.namespace} name={s.name} />
                      </td>
                      <td className={`${tdClass} text-xs`}>{s.type}</td>
                      <td className={`${tdClass} text-xs`}>
                        {s.keys.length === 0
                          ? "–"
                          : s.keys.map((k) => (
                              <div key={k.name} className="break-all">
                                <span className="font-mono">{k.name}</span>{" "}
                                <span className="text-slate-500">{tr("c.kube.resources.bytes_verborgen", { bytes: k.bytes })}</span>
                              </div>
                            ))}
                      </td>
                      <td className={`${tdClass} text-slate-500`} title={s.created_at}>
                        {age(s.created_at)}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </Table>
            )}
          </Card>
        </>
      )}
    </div>
  );
}

export function EventsTab({
  id,
  namespace,
  system,
  warnings,
  onWarnings,
}: TabProps & { warnings: boolean; onWarnings: (on: boolean) => void }) {
  const events = useKubeEvents(id, namespace, system, warnings);
  return (
    <div className="space-y-4">
      <Learn
        commands={[
          kubectl(`get events ${nsFlag(namespace)} --sort-by=.lastTimestamp`),
          kubectl(`get events ${nsFlag(namespace)} --field-selector type=Warning`),
        ]}
      >
        <p>
          {tr("c.kube.resources.kubernetes_schrijft_een")}{" "}<strong>{tr("c.kube.resources.event")}</strong> {" "}{tr("c.kube.resources.bij_alles_wat_het_doet")}{" "}<strong>{tr("c.kube.resources.warnings")}</strong> {" "}{tr("c.kube.resources.staan_bovenaan_daar_zie_je")}</p>
      </Learn>
      <label className="inline-flex cursor-pointer items-center gap-2 text-sm text-slate-700 dark:text-slate-300">
        <input type="checkbox" className="size-4" checked={warnings} onChange={(e) => onWarnings(e.target.checked)} />
        {tr("c.kube.resources.alleen_waarschuwingen")}</label>
      {events.isError && <KubeError error={events.error} />}
      {events.data &&
        (events.data.length === 0 ? (
          <Empty>
            {tr("common.geen")}{" "}{warnings ? tr("c.kube.resources.waarschuwingen") : tr("c.kube.resources.events")}
            {namespace ? ` in ${namespace}` : ""} {" "}{tr("c.kube.resources.in_het_laatste_uur")}</Empty>
        ) : (
          <Card>
            <EventList clusterId={id} events={events.data} />
            {events.data.length >= 300 && <p className="mt-3 text-xs text-slate-500">{tr("c.kube.resources.de_300_belangrijkste_en_nieuwste")}</p>}
          </Card>
        ))}
    </div>
  );
}

// typeKey is groep/versie/soort, zoals apps/v1/deployments; de kerngroep
// is leeg.
export function typeKey(t: Pick<KubeResourceType, "group" | "version" | "resource">) {
  return `${t.group}/${t.version}/${t.resource}`;
}

export function AllTab({ id, namespace, system, type, onType }: TabProps & { type: string; onType: (key: string) => void }) {
  const types = useKubeResources(id);
  const learning = useKubeLearning();
  const chosen = types.data?.find((t) => typeKey(t) === type) ?? types.data?.find((t) => t.resource === "pods" && t.group === "");
  const objects = useKubeObjects(id, chosen, namespace, system);
  const groups = new Map<string, KubeResourceType[]>();
  for (const t of types.data ?? []) {
    const g = t.group || tr("c.kube.resources.kern");
    groups.set(g, [...(groups.get(g) ?? []), t]);
  }
  return (
    <div className="space-y-4">
      <Learn commands={[kubectl("api-resources"), kubectl(`get ${chosen?.resource ?? "pods"} ${nsFlag(namespace)}`)]}>
        <p>
          {tr("c.kube.resources.alles_in_kubernetes_is_een")}{" "}<strong>{tr("c.kube.resources.soort")}</strong> {" "}{tr("c.kube.resources.kind_en_elke_soort_hoort")}{" "}
          <strong>{tr("c.kube.resources.api_groep")}</strong>{tr("c.kube.resources.pods_in_de_kerngroep_deployments")}{" "}<code>apps</code>{tr("c.kube.resources.apps_zoals_traefik_voegen_hun")}</p>
      </Learn>
      {types.isError && <KubeError error={types.error} />}
      {types.data && (
        <Select
          className="w-auto max-w-full"
          aria-label={tr("common.soort")}
          value={chosen ? typeKey(chosen) : ""}
          onChange={(e) => onType(e.target.value)}
        >
          {[...groups.entries()].map(([g, ts]) => (
            <optgroup key={g} label={g}>
              {ts.map((t) => (
                <option key={typeKey(t)} value={typeKey(t)}>
                  {t.kind} ({t.resource})
                </option>
              ))}
            </optgroup>
          ))}
        </Select>
      )}
      {chosen && learning.on && objectHelp[chosen.kind] && (
        <p className="text-sm text-slate-600 dark:text-slate-400">{objectHelp[chosen.kind]}</p>
      )}
      {objects.isError && <KubeError error={objects.error} />}
      {chosen &&
        objects.data &&
        (objects.data.length === 0 ? (
          <Empty>
            {tr("c.kube.resources.geen", { kind: chosen.kind })}{chosen.namespaced && namespace ? ` in ${namespace}` : ""}.
            {chosen.namespaced && !system && !namespace && tr("c.kube.resources.zet_systeem_tonen_aan_om")}
          </Empty>
        ) : (
          <Table>
            <thead className="border-b border-slate-200 dark:border-slate-800">
              <tr>
                <th className={thClass}>{tr("common.naam")}</th>
                {chosen.namespaced && <th className={thClass}>{tr("c.kube.resources.namespace")}</th>}
                <th className={thClass}>{tr("common.status")}</th>
                <th className={thClass}>{tr("common.leeftijd")}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
              {objects.data.map((o) => (
                <tr key={`${o.namespace}/${o.name}`}>
                  <td className={`${tdClass} font-medium break-all`}>
                    <ObjectLink
                      clusterId={id}
                      objRef={{
                        group: chosen.group,
                        version: chosen.version,
                        resource: chosen.resource,
                        namespace: o.namespace,
                        name: o.name,
                      }}
                    >
                      {o.name}
                    </ObjectLink>
                  </td>
                  {chosen.namespaced && <td className={tdClass}>{o.namespace}</td>}
                  <td className={cx(tdClass, (o.status.startsWith("Niet ") || o.status.startsWith("Not ")) && "text-amber-700 dark:text-amber-300")}>
                    {o.status || "–"}
                  </td>
                  <td className={`${tdClass} text-slate-500`} title={o.created_at}>
                    {age(o.created_at)}
                  </td>
                </tr>
              ))}
            </tbody>
          </Table>
        ))}
    </div>
  );
}
