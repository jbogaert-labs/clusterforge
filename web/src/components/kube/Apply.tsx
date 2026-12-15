"use client";

import { askConfirm } from "@/components/Confirm";
import { useState, type ReactNode } from "react";
import { Diff } from "@/components/gitops/bits";
import { useConfirm } from "@/components/kube/Actions";
import { CodeBlock, KubeError, Learn, ObjectLink, sentence } from "@/components/kube/Kube";
import { Alert, Badge, Button, Input, Label, Select, Textarea, cx } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import {
  kubectl,
  refOf,
  systemNamespaces,
  useKubeApply,
  useKubeLearning,
  type KubeApplyObject,
  type KubeApplyResult,
  type KubeOverview,
} from "@/lib/kube";
import { tr } from "@/lib/tr";

// Een app zet je op met een formulier, met een Helm-chart of met eigen
// YAML. Alle drie maken YAML, en die gaat langs dezelfde weg: Controleren
// is een dry-run met het verschil per object, en pas Toepassen verandert
// het cluster.

export type ApplyMode = "app" | "helm" | "yaml";

export const applyModes: { id: ApplyMode; label: string; help: string }[] = [
  { id: "app", label: tr("c.kube.apply.nieuwe_app"), help: tr("c.kube.apply.een_image_laten_draaien_met") },
  { id: "helm", label: tr("c.kube.apply.helm_chart"), help: tr("c.kube.apply.een_kant_en_klaar_pakket") },
  { id: "yaml", label: tr("c.kube.apply.eigen_yaml"), help: tr("c.kube.apply.yaml_plakken_zoals_voor_kubectl") },
];

export function ApplyTab({
  id,
  o,
  mode,
  onMode,
}: {
  id: string;
  o: KubeOverview;
  mode: ApplyMode;
  onMode: (m: ApplyMode) => void;
}) {
  return (
    <div className="space-y-4">
      <Learn
        commands={[
          kubectl("apply --server-side --dry-run=server -f app.yaml"),
          kubectl("diff --server-side -f app.yaml"),
          kubectl("apply --server-side -f app.yaml"),
        ]}
      >
        <p>
          {tr("c.kube.apply.in_kubernetes_beschrijf_je_in")}{" "}<code>---</code> {" "}{tr("c.kube.apply.scheidt_ze")}</p>
        <p>
          <strong>{tr("c.kube.apply.controleren")}</strong> {" "}{tr("c.kube.apply.stuurt_de_yaml_naar_de")}{" "}<strong>{tr("common.toepassen")}</strong> {" "}{tr("c.kube.apply.verandert_het_cluster_nog_eens")}</p>
        <p>{tr("c.kube.apply.met_kubectl_zet_je_de")}</p>
      </Learn>

      <div className="grid gap-2 sm:grid-cols-3" role="radiogroup" aria-label={tr("c.kube.apply.hoe_wil_je_iets_uitrollen")}>
        {applyModes.map((m) => (
          <button
            key={m.id}
            type="button"
            role="radio"
            aria-checked={mode === m.id}
            onClick={() => onMode(m.id)}
            className={cx(
              "rounded-lg border px-4 py-3 text-left text-sm",
              mode === m.id
                ? "border-brand-500 bg-brand-50 ring-1 ring-brand-500 dark:border-sky-500 dark:bg-slate-800 dark:ring-sky-500"
                : "border-slate-200 bg-white hover:border-slate-300 dark:border-slate-800 dark:bg-slate-900 dark:hover:border-slate-700",
            )}
          >
            <span className="block font-medium">{m.label}</span>
            <span className="mt-0.5 block text-xs text-slate-500">{m.help}</span>
          </button>
        ))}
      </div>

      {/* Verborgen in plaats van weg: wat je invulde, blijft als je wisselt. */}
      <div hidden={mode !== "app"}>
        <AppForm id={id} o={o} />
      </div>
      <div hidden={mode !== "helm"}>
        <HelmForm id={id} o={o} />
      </div>
      <div hidden={mode !== "yaml"}>
        <YamlForm id={id} o={o} />
      </div>
    </div>
  );
}

// q zet tekst in YAML: zonder aanhalingstekens als dat veilig is, anders
// zoals in JSON, wat ook geldige YAML is.
function q(s: string) {
  const plain = /^[A-Za-z0-9][A-Za-z0-9._/:@-]*$/.test(s) && !s.endsWith(":");
  const special = /^(true|false|yes|no|on|off|y|n|null|~|0x[0-9a-f]+|0o[0-7]+|[-+.0-9e_:]+)$/i.test(s);
  return plain && !special ? s : JSON.stringify(s);
}

// webHost is het standaard webadres: een naam onder nip.io met het VIP
// erin, die zonder eigen DNS naar het VIP wijst.
function webHost(name: string, vip: string) {
  return vip ? `${name}.${vip}.nip.io` : `${name}.example.com`;
}

// Block is één object van de YAML, met uitleg voor de leermodus.
type Block = { title: string; help: ReactNode; yaml: string };

function joinBlocks(blocks: Block[]) {
  return blocks.map((b) => b.yaml).join("---\n");
}

// dutch vertaalt de zinnen van de API die een beginner het vaakst ziet.
function dutch(msg: string) {
  if (msg === "Required value") return tr("c.kube.apply.dit_veld_is_verplicht");
  return msg.replace(/^Invalid value: /, tr("c.kube.apply.ongeldige_waarde"));
}

// fieldErrors legt de fouten van de API bij de velden van een formulier.
function fieldErrors<K extends string>(r: KubeApplyResult | undefined, at: (kind: string, field: string) => K | null) {
  const out: Partial<Record<K, string>> = {};
  for (const o of r?.objects ?? []) {
    for (const e of o.errors) {
      const k = at(o.kind, e.field);
      if (k && !out[k]) out[k] = dutch(e.message);
    }
  }
  return out;
}

function FormField({
  label,
  id,
  hint,
  error,
  children,
}: {
  label: string;
  id: string;
  hint?: ReactNode;
  error?: string;
  children: ReactNode;
}) {
  return (
    <div>
      <Label htmlFor={id}>{label}</Label>
      {children}
      {error ? (
        <p className="mt-1 text-xs text-red-700 dark:text-red-300">{error}</p>
      ) : (
        hint && <p className="mt-1 text-xs text-slate-500">{hint}</p>
      )}
    </div>
  );
}

// Een ring, geen randkleur: die zou botsen met de rand van het invulvak.
const invalidClass = "ring-1 ring-red-400 dark:ring-red-700";

// YamlView toont de YAML naast een formulier; in de leermodus per object,
// met uitleg erbij.
function YamlView({ blocks }: { blocks: Block[] }) {
  const learning = useKubeLearning();
  const all = joinBlocks(blocks);
  if (!learning.on) return <CodeBlock text={all} className="max-h-[40rem]" />;
  return (
    <div className="space-y-4">
      {blocks.map((b) => (
        <div key={b.title} className="space-y-1.5">
          <p className="text-sm font-medium">{b.title}</p>
          <p className="text-xs leading-relaxed text-slate-600 dark:text-slate-400">{b.help}</p>
          <CodeBlock text={b.yaml} />
        </div>
      ))}
      <details>
        <summary className="cursor-pointer text-xs text-slate-600 dark:text-slate-400">{tr("c.kube.apply.alles_in_een_om_te")}</summary>
        <div className="mt-2">
          <CodeBlock text={all} />
        </div>
      </details>
    </div>
  );
}

// ---- Nieuwe app ----

type AppInput = {
  name: string;
  namespace: string;
  image: string;
  port: string;
  replicas: string;
  env: string;
  volume: boolean;
  size: string;
  mount: string;
  url: string;
  urlEdited: boolean;
};

type AppKey = "name" | "namespace" | "image" | "port" | "replicas" | "env" | "size" | "mount" | "url";

const emptyApp: AppInput = {
  name: "",
  namespace: "default",
  image: "",
  port: "",
  replicas: "1",
  env: "",
  volume: false,
  size: "1",
  mount: "/data",
  url: "",
  urlEdited: false,
};

const whoamiApp: AppInput = { ...emptyApp, name: "whoami", image: "traefik/whoami:v1.11", port: "80", replicas: "2" };

// appField zegt bij welk veld van het formulier een fout van de API hoort.
function appField(kind: string, field: string): AppKey | null {
  if (kind === "Namespace" || field === "metadata.namespace") return "namespace";
  if (field === "metadata.name") return "name";
  if (kind === "Deployment") {
    if (field === "spec.replicas") return "replicas";
    if (field.endsWith(".image")) return "image";
    if (field.includes(".ports")) return "port";
    if (field.includes(".env")) return "env";
    if (field.includes(".volumeMounts")) return "mount";
    if (field.includes("labels") || field.includes("selector") || field.endsWith(".name")) return "name";
  }
  if (kind === "Service" && field.startsWith("spec.ports")) return "port";
  if (kind === "Ingress" && field.includes(".host")) return "url";
  if (kind === "PersistentVolumeClaim" && field.startsWith("spec.resources")) return "size";
  return null;
}

// appBlocks maakt de objecten van een app. missing zijn velden die nog
// leeg zijn; problems zijn fouten die het formulier zelf al ziet.
function appBlocks(a: AppInput, vip: string, namespaces: string[]) {
  const problems: Partial<Record<AppKey, string>> = {};
  const name = a.name.trim();
  const ns = a.namespace.trim() || "default";
  const image = a.image.trim();
  const missing = !name || !image;

  const port = a.port.trim() === "" ? null : Number(a.port);
  if (port !== null && !Number.isInteger(port)) problems.port = tr("c.kube.apply.een_poort_is_een_getal");
  const replicas = Number(a.replicas);
  if (a.replicas.trim() === "" || !Number.isInteger(replicas) || replicas < 0 || replicas > 20) {
    problems.replicas = tr("c.kube.apply.kies_0_tot_20_pods");
  }
  const env: [string, string][] = [];
  a.env.split("\n").forEach((line, i) => {
    if (line.trim() === "") return;
    const at = line.indexOf("=");
    if (at <= 0) {
      problems.env ??= tr("c.kube.apply.regel_schrijf_naam_waarde", { v: i + 1 });
      return;
    }
    env.push([line.slice(0, at).trim(), line.slice(at + 1)]);
  });
  const size = Number(a.size);
  if (a.volume && (!Number.isFinite(size) || size <= 0)) problems.size = tr("c.kube.apply.hoeveel_gib_bijvoorbeeld_1");
  if (a.volume && !a.mount.trim().startsWith("/")) problems.mount = tr("c.kube.apply.een_pad_in_de_container");
  const typed = a.url
    .trim()
    .replace(/^https?:\/\//, "")
    .replace(/\/$/, "");
  const host = port === null ? "" : a.urlEdited ? typed : name ? webHost(name, vip) : "";

  const n = q(name || "naam");
  const label = `app.kubernetes.io/name: ${n}`;
  const blocks: Block[] = [];
  if (!namespaces.includes(ns)) {
    blocks.push({
      title: tr("c.kube.apply.namespace", { ns }),
      help: tr("c.kube.apply.een_namespace_is_een_map", { ns }),
      yaml: ["apiVersion: v1", "kind: Namespace", "metadata:", `  name: ${q(ns)}`, ""].join("\n"),
    });
  }
  const claim = q(`${name || "naam"}-data`);
  if (a.volume) {
    blocks.push({
      title: tr("c.kube.apply.persistentvolumeclaim_opslag"),
      help: (
        <>
          {tr("c.kube.apply.vraagt_gib_opslag_die_blijft", { size: a.size })}</>
      ),
      yaml: [
        "apiVersion: v1",
        "kind: PersistentVolumeClaim",
        "metadata:",
        `  name: ${claim}`,
        `  namespace: ${q(ns)}`,
        "spec:",
        "  accessModes:",
        "    - ReadWriteOnce",
        "  resources:",
        "    requests:",
        `      storage: ${a.size.trim() || "1"}Gi`,
        "",
      ].join("\n"),
    });
  }
  blocks.push({
    title: tr("c.kube.apply.deployment_de_app_zelf"),
    help: (
      <>
        {tr("c.kube.apply.houdt", { replicas: a.replicas || "0" })}{" "}{replicas === 1 ? tr("common.pod") : tr("common.pods_2")} {" "}{tr("c.kube.apply.met_dit_image_draaiend_de")}{" "}<code>selector</code> {" "}{tr("c.kube.apply.kiest_de_pods_op_hun")}{" "}<code>template</code> {" "}{tr("c.kube.apply.zegt_hoe_een_pod_eruitziet")}{a.volume && (
          <>
            {" "}
            <code>Recreate</code> {" "}{tr("c.kube.apply.stopt_bij_een_nieuwe_versie")}</>
        )}
      </>
    ),
    yaml: [
      "apiVersion: apps/v1",
      "kind: Deployment",
      "metadata:",
      `  name: ${n}`,
      `  namespace: ${q(ns)}`,
      "  labels:",
      `    ${label}`,
      "spec:",
      `  replicas: ${Number.isInteger(replicas) ? replicas : q(a.replicas)}`,
      ...(a.volume ? ["  strategy:", "    type: Recreate"] : []),
      "  selector:",
      "    matchLabels:",
      `      ${label}`,
      "  template:",
      "    metadata:",
      "      labels:",
      `        ${label}`,
      "    spec:",
      "      containers:",
      `        - name: ${n}`,
      `          image: ${q(image || "image")}`,
      ...(port !== null
        ? [
            "          ports:",
            "            - name: http",
            `              containerPort: ${Number.isInteger(port) ? port : q(a.port)}`,
          ]
        : []),
      ...(env.length > 0
        ? [
            "          env:",
            ...env.flatMap(([k, v]) => [`            - name: ${q(k)}`, `              value: ${JSON.stringify(v)}`]),
          ]
        : []),
      ...(a.volume
        ? ["          volumeMounts:", "            - name: data", `              mountPath: ${q(a.mount.trim())}`]
        : []),
      ...(a.volume
        ? ["      volumes:", "        - name: data", "          persistentVolumeClaim:", `            claimName: ${claim}`]
        : []),
      "",
    ].join("\n"),
  });
  if (port !== null) {
    blocks.push({
      title: tr("c.kube.apply.service_een_adres_in_het"),
      help: (
        <>
          {tr("c.kube.apply.andere_pods_bereiken_de_app")}{" "}
          <code>
            http://{name || "naam"}.{ns}
          </code>{" "}
          {tr("c.kube.apply.op_poort_80_de_service", { port: a.port })}</>
      ),
      yaml: [
        "apiVersion: v1",
        "kind: Service",
        "metadata:",
        `  name: ${n}`,
        `  namespace: ${q(ns)}`,
        "spec:",
        "  selector:",
        `    ${label}`,
        "  ports:",
        "    - name: http",
        "      port: 80",
        "      targetPort: http",
        "",
      ].join("\n"),
    });
  }
  if (host) {
    blocks.push({
      title: tr("c.kube.apply.ingress_het_webadres"),
      help: (
        <>
          {tr("c.kube.apply.traefik_de_webserver_van_k3s", { host })}{host.endsWith(".nip.io") && (
            <> {" "}{tr("c.kube.apply.nip_io_laat_elke_naam", { host })}</>
          )}
        </>
      ),
      yaml: [
        "apiVersion: networking.k8s.io/v1",
        "kind: Ingress",
        "metadata:",
        `  name: ${n}`,
        `  namespace: ${q(ns)}`,
        "spec:",
        "  ingressClassName: traefik",
        "  rules:",
        `    - host: ${q(host)}`,
        "      http:",
        "        paths:",
        "          - path: /",
        "            pathType: Prefix",
        "            backend:",
        "              service:",
        `                name: ${n}`,
        "                port:",
        "                  name: http",
        "",
      ].join("\n"),
    });
  }
  return { blocks, missing, problems, host, hasPort: port !== null };
}

function AppForm({ id, o }: { id: string; o: KubeOverview }) {
  const [a, setA] = useState<AppInput>(emptyApp);
  const set = (patch: Partial<AppInput>) => setA((old) => ({ ...old, ...patch }));
  const { blocks, missing, problems, host, hasPort } = appBlocks(a, o.vip ?? "", o.namespaces);
  const yaml = joinBlocks(blocks);
  const flow = useApplyFlow(id, yaml, "default");
  const server = fieldErrors(flow.fresh?.result, appField);
  const err = (k: AppKey) => server[k] ?? problems[k];
  const ns = a.namespace.trim() || "default";
  const blocker = missing
    ? tr("c.kube.apply.vul_minstens_een_naam_en")
    : Object.keys(problems).length > 0
      ? tr("c.kube.apply.los_eerst_de_fouten_in")
      : null;
  const ownNamespaces = o.namespaces.filter((x) => !systemNamespaces.includes(x));

  return (
    <div className="space-y-6">
      <div className="grid gap-6 lg:grid-cols-2">
        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault();
            if (!blocker) flow.check(false);
          }}
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <p className="text-sm text-slate-600 dark:text-slate-400">{tr("c.kube.apply.bij_yaml_zie_je_meteen")}</p>
            <Button type="button" variant="secondary" onClick={() => setA(whoamiApp)}>
              {tr("c.kube.apply.voorbeeld_whoami")}</Button>
          </div>
          <div className="grid gap-4 sm:grid-cols-2">
            <FormField label={tr("common.naam")} id="app-name" error={err("name")} hint={tr("c.kube.apply.kleine_letters_cijfers_en_zoals")}>
              <Input
                id="app-name"
                value={a.name}
                placeholder={tr("c.kube.apply.whoami")}
                autoComplete="off"
                spellCheck={false}
                className={cx(err("name") && invalidClass)}
                onChange={(e) => set({ name: e.target.value })}
              />
            </FormField>
            <FormField
              label="Namespace"
              id="app-ns"
              error={err("namespace")}
              hint={o.namespaces.includes(ns) ? tr("c.kube.apply.bestaat_al") : tr("c.kube.apply.nieuw_kubernetes_maakt_hem_eerst")}
            >
              <Input
                id="app-ns"
                list="app-ns-list"
                value={a.namespace}
                autoComplete="off"
                spellCheck={false}
                className={cx(err("namespace") && invalidClass)}
                onChange={(e) => set({ namespace: e.target.value })}
              />
              <datalist id="app-ns-list">
                {ownNamespaces.map((x) => (
                  <option key={x} value={x} />
                ))}
              </datalist>
            </FormField>
          </div>
          <FormField
            label={tr("common.image")}
            id="app-image"
            error={err("image")}
            hint={tr("c.kube.apply.van_docker_hub_of_een")}
          >
            <Input
              id="app-image"
              value={a.image}
              placeholder="traefik/whoami:v1.11"
              autoComplete="off"
              spellCheck={false}
              className={cx("font-mono", err("image") && invalidClass)}
              onChange={(e) => set({ image: e.target.value })}
            />
          </FormField>
          <div className="grid gap-4 sm:grid-cols-2">
            <FormField
              label={tr("common.poort")}
              id="app-port"
              error={err("port")}
              hint={tr("c.kube.apply.waar_de_app_in_de")}
            >
              <Input
                id="app-port"
                inputMode="numeric"
                value={a.port}
                placeholder="80"
                className={cx(err("port") && invalidClass)}
                onChange={(e) => set({ port: e.target.value.trim() })}
              />
            </FormField>
            <FormField
              label={tr("c.kube.apply.aantal_pods")}
              id="app-replicas"
              error={err("replicas")}
              hint={tr("c.kube.apply.kubernetes_houdt_er_altijd_zoveel")}
            >
              <Input
                id="app-replicas"
                type="number"
                min={0}
                max={20}
                value={a.replicas}
                className={cx(err("replicas") && invalidClass)}
                onChange={(e) => set({ replicas: e.target.value })}
              />
            </FormField>
          </div>
          <FormField
            label={tr("c.kube.apply.omgevingsvariabelen")}
            id="app-env"
            error={err("env")}
            hint={tr("c.kube.apply.een_per_regel_naam_waarde")}
          >
            <Textarea
              id="app-env"
              rows={3}
              value={a.env}
              placeholder={tr("c.kube.apply.tz_europe_brussels_log_level")}
              spellCheck={false}
              className={cx("font-mono text-xs", err("env") && invalidClass)}
              onChange={(e) => set({ env: e.target.value })}
            />
          </FormField>
          <div className="space-y-3 rounded-md border border-slate-200 p-3 dark:border-slate-800">
            <label className="flex cursor-pointer items-start gap-2 text-sm">
              <input
                type="checkbox"
                className="mt-0.5 size-4"
                checked={a.volume}
                onChange={(e) => set({ volume: e.target.checked })}
              />
              <span>
                <span className="font-medium">{tr("c.kube.apply.opslag_die_blijft")}</span>
                <span className="block text-xs text-slate-500">
                  {tr("c.kube.apply.voor_data_die_een_herstart")}</span>
              </span>
            </label>
            {a.volume && (
              <div className="grid gap-4 sm:grid-cols-2">
                <FormField label={tr("c.kube.apply.grootte_gib")} id="app-size" error={err("size")}>
                  <Input
                    id="app-size"
                    inputMode="decimal"
                    value={a.size}
                    className={cx(err("size") && invalidClass)}
                    onChange={(e) => set({ size: e.target.value.trim() })}
                  />
                </FormField>
                <FormField label={tr("c.kube.apply.pad_in_de_container")} id="app-mount" error={err("mount")}>
                  <Input
                    id="app-mount"
                    value={a.mount}
                    spellCheck={false}
                    className={cx("font-mono", err("mount") && invalidClass)}
                    onChange={(e) => set({ mount: e.target.value })}
                  />
                </FormField>
              </div>
            )}
          </div>
          <FormField
            label={tr("c.kube.apply.webadres")}
            id="app-url"
            error={err("url")}
            hint={
              !hasPort
                ? tr("c.kube.apply.een_webadres_heeft_een_poort")
                : o.vip
                  ? tr("c.kube.apply.standaard_naam_nip_io_die", { vip: o.vip })
                  : tr("c.kube.apply.dit_cluster_heeft_geen_vip")
            }
          >
            <Input
              id="app-url"
              value={hasPort ? (a.urlEdited ? a.url : host) : ""}
              disabled={!hasPort}
              placeholder={hasPort ? tr("c.kube.apply.geen_webadres") : ""}
              autoComplete="off"
              spellCheck={false}
              className={cx("font-mono", err("url") && invalidClass)}
              onChange={(e) => set({ url: e.target.value, urlEdited: true })}
            />
          </FormField>
        </form>
        <div className="min-w-0 space-y-2 lg:sticky lg:top-4 lg:max-h-[calc(100vh-2rem)] lg:self-start lg:overflow-y-auto">
          <p className="text-sm font-medium">YAML</p>
          <YamlView blocks={blocks} />
        </div>
      </div>
      <ApplyPanel clusterId={id} flow={flow} yaml={yaml} blocker={blocker} url={host} />
    </div>
  );
}

// ---- Helm-chart ----

type HelmInput = { name: string; repo: string; chart: string; version: string; namespace: string; values: string };
type HelmKey = "name" | "repo" | "chart" | "version" | "namespace" | "values";

const emptyHelm: HelmInput = { name: "", repo: "", chart: "", version: "", namespace: "", values: "" };

// podinfo is een kleine webapp om Kubernetes mee te leren, met een chart
// die een Ingress kan maken.
function podinfo(vip: string): HelmInput {
  const values = vip
    ? [
        "replicaCount: 2",
        "ingress:",
        "  enabled: true",
        "  className: traefik",
        "  hosts:",
        `    - host: podinfo.${vip}.nip.io`,
        "      paths:",
        "        - path: /",
        "          pathType: ImplementationSpecific",
      ]
    : ["replicaCount: 2"];
  return {
    name: "podinfo",
    repo: "https://stefanprodan.github.io/podinfo",
    chart: "podinfo",
    version: "",
    namespace: "podinfo",
    values: values.join("\n"),
  };
}

function helmField(kind: string, field: string): HelmKey | null {
  if (kind !== "HelmChart") return null;
  if (field === "metadata.name") return "name";
  if (field === "spec.valuesContent") return "values";
  if (field === "spec.repo") return "repo";
  if (field === "spec.chart") return "chart";
  if (field === "spec.version") return "version";
  if (field === "spec.targetNamespace") return "namespace";
  return null;
}

function helmBlock(h: HelmInput): { block: Block; name: string; ns: string } {
  const chart = h.chart.trim();
  const name = h.name.trim() || chart.split("/").pop() || "";
  const ns = h.namespace.trim() || name;
  const values = h.values.replace(/\s+$/, "");
  const lines = values.split("\n");
  // Begint de eerste regel ingesprongen, dan zegt een getal hoe ver de
  // values zelf inspringen.
  const first = lines.find((l) => l.trim() !== "") ?? "";
  const indicator = /^\s/.test(first) ? "|2-" : "|-";
  const yaml = [
    "apiVersion: helm.cattle.io/v1",
    "kind: HelmChart",
    "metadata:",
    `  name: ${q(name || "naam")}`,
    "  namespace: kube-system",
    "spec:",
    ...(h.repo.trim() ? [`  repo: ${q(h.repo.trim())}`] : []),
    `  chart: ${q(chart || "chart")}`,
    ...(h.version.trim() ? [`  version: ${q(h.version.trim())}`] : []),
    `  targetNamespace: ${q(ns || "namespace")}`,
    "  createNamespace: true",
    ...(values.trim() ? [`  valuesContent: ${indicator}`, ...lines.map((l) => (l === "" ? "" : `    ${l}`))] : []),
    "",
  ].join("\n");
  return {
    name,
    ns,
    block: {
      title: "HelmChart",
      help: (
        <>
          {tr("c.kube.apply.een_object_voor_de_helm", { chart: chart || "…", ns: ns || "…" })}</>
      ),
      yaml,
    },
  };
}

function HelmForm({ id, o }: { id: string; o: KubeOverview }) {
  const [h, setH] = useState<HelmInput>(emptyHelm);
  const set = (patch: Partial<HelmInput>) => setH((old) => ({ ...old, ...patch }));
  const { block, name, ns } = helmBlock(h);
  const flow = useApplyFlow(id, block.yaml, "kube-system");
  const server = fieldErrors(flow.fresh?.result, helmField);
  const blocker = !h.chart.trim() ? tr("c.kube.apply.vul_minstens_de_chart_in") : null;
  const job = `helm-install-${name || "naam"}`;

  return (
    <div className="space-y-6">
      <Learn
        title={tr("c.kube.apply.wat_is_helm")}
        commands={[
          kubectl("get helmcharts -n kube-system"),
          kubectl(`logs -n kube-system job/${job}`),
          kubectl(`get all -n ${ns || "<namespace>"}`),
        ]}
      >
        <p>
          {tr("c.kube.apply.helm_is_een_pakketbeheerder_voor")}{" "}<strong>{tr("c.kube.apply.chart")}</strong> {" "}{tr("c.kube.apply.is_een_pakket_met_yaml")}{" "}
          <strong>{tr("c.kube.apply.values")}</strong> {" "}{tr("c.kube.apply.vul_je_ze_in_zoals")}</p>
        <p>
          {tr("c.kube.apply.k3s_heeft_helm_ingebouwd_maak", { job })}</p>
      </Learn>
      <div className="grid gap-6 lg:grid-cols-2">
        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault();
            if (!blocker) flow.check(false);
          }}
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <p className="text-sm text-slate-600 dark:text-slate-400">
              {tr("c.kube.apply.bij_yaml_zie_je_meteen_2")}</p>
            <Button type="button" variant="secondary" onClick={() => setH(podinfo(o.vip ?? ""))}>
              {tr("c.kube.apply.voorbeeld_podinfo")}</Button>
          </div>
          <FormField
            label={tr("common.repository")}
            id="helm-repo"
            error={server.repo}
            hint={tr("c.kube.apply.het_adres_van_de_helm")}
          >
            <Input
              id="helm-repo"
              value={h.repo}
              placeholder="https://stefanprodan.github.io/podinfo"
              autoComplete="off"
              spellCheck={false}
              className={cx("font-mono", server.repo && invalidClass)}
              onChange={(e) => set({ repo: e.target.value })}
            />
          </FormField>
          <div className="grid gap-4 sm:grid-cols-2">
            <FormField label={tr("c.kube.apply.chart_2")} id="helm-chart" error={server.chart}>
              <Input
                id="helm-chart"
                value={h.chart}
                placeholder={tr("c.kube.apply.podinfo")}
                autoComplete="off"
                spellCheck={false}
                className={cx("font-mono", server.chart && invalidClass)}
                onChange={(e) => set({ chart: e.target.value })}
              />
            </FormField>
            <FormField label={tr("common.versie")} id="helm-version" error={server.version} hint={tr("c.kube.apply.leeg_de_nieuwste_vast_is")}>
              <Input
                id="helm-version"
                value={h.version}
                placeholder={tr("c.kube.apply.nieuwste")}
                autoComplete="off"
                spellCheck={false}
                className={cx("font-mono", server.version && invalidClass)}
                onChange={(e) => set({ version: e.target.value })}
              />
            </FormField>
            <FormField label={tr("common.naam")} id="helm-name" error={server.name} hint={tr("c.kube.apply.de_naam_van_de_installatie")}>
              <Input
                id="helm-name"
                value={h.name}
                placeholder={h.chart.trim().split("/").pop() || tr("c.kube.apply.podinfo")}
                autoComplete="off"
                spellCheck={false}
                className={cx(server.name && invalidClass)}
                onChange={(e) => set({ name: e.target.value })}
              />
            </FormField>
            <FormField label="Namespace" id="helm-ns" error={server.namespace} hint={tr("c.kube.apply.waar_de_app_komt_leeg")}>
              <Input
                id="helm-ns"
                value={h.namespace}
                placeholder={name || tr("c.kube.apply.podinfo")}
                autoComplete="off"
                spellCheck={false}
                className={cx(server.namespace && invalidClass)}
                onChange={(e) => set({ namespace: e.target.value })}
              />
            </FormField>
          </div>
          <FormField
            label={tr("c.kube.apply.values_2")}
            id="helm-values"
            error={server.values}
            hint={tr("c.kube.apply.yaml_die_de_standaard_values")}
          >
            <Textarea
              id="helm-values"
              rows={10}
              value={h.values}
              placeholder={"replicaCount: 2"}
              spellCheck={false}
              wrap="off"
              className={cx("font-mono text-xs", server.values && invalidClass)}
              onChange={(e) => set({ values: e.target.value })}
            />
          </FormField>
        </form>
        <div className="min-w-0 space-y-2 lg:sticky lg:top-4 lg:max-h-[calc(100vh-2rem)] lg:self-start lg:overflow-y-auto">
          <p className="text-sm font-medium">YAML</p>
          <YamlView blocks={[block]} />
        </div>
      </div>
      <ApplyPanel
        clusterId={id}
        flow={flow}
        yaml={block.yaml}
        blocker={blocker}
        after={
          <p>
            {tr("c.kube.apply.de_helm_controller_installeert_de")}{" "}
            <ObjectLink clusterId={id} objRef={refOf(tr("c.kube.apply.job"), "kube-system", job)}>
              {job}
            </ObjectLink>
            {tr("c.kube.apply.daarna_staat_de_app_bij", { ns })}</p>
        }
      />
    </div>
  );
}

// ---- Eigen YAML ----

type Example = { id: string; label: string; help: string; yaml: string };

function examples(vip: string): Example[] {
  const ingress = (name: string) =>
    [
      "apiVersion: networking.k8s.io/v1",
      "kind: Ingress",
      "metadata:",
      `  name: ${name}`,
      "spec:",
      "  ingressClassName: traefik",
      "  rules:",
      `    - host: ${webHost(name, vip)}`,
      "      http:",
      "        paths:",
      "          - path: /",
      "            pathType: Prefix",
      "            backend:",
      "              service:",
      `                name: ${name}`,
      "                port:",
      "                  name: http",
    ].join("\n");
  const service = (name: string) =>
    [
      "apiVersion: v1",
      "kind: Service",
      "metadata:",
      `  name: ${name}`,
      "spec:",
      "  selector:",
      `    app.kubernetes.io/name: ${name}`,
      "  ports:",
      "    - name: http",
      "      port: 80",
      "      targetPort: http",
    ].join("\n");
  return [
    {
      id: "whoami",
      label: tr("c.kube.apply.whoami_deployment_service_en_ingress"),
      help: tr("c.kube.apply.een_kleine_webserver_die_toont"),
      yaml: [
        tr("c.kube.apply.whoami_toont_bij_elk_verzoek"),
        "apiVersion: apps/v1",
        "kind: Deployment",
        "metadata:",
        "  name: whoami",
        "spec:",
        "  replicas: 2",
        "  selector:",
        "    matchLabels:",
        "      app.kubernetes.io/name: whoami",
        "  template:",
        "    metadata:",
        "      labels:",
        "        app.kubernetes.io/name: whoami",
        "    spec:",
        "      containers:",
        "        - name: whoami",
        "          image: traefik/whoami:v1.11",
        "          ports:",
        "            - name: http",
        "              containerPort: 80",
        "---",
        service("whoami"),
        "---",
        ingress("whoami"),
        "",
      ].join("\n"),
    },
    {
      id: "nginx",
      label: tr("c.kube.apply.nginx_twee_pods_en_een"),
      help: tr("c.kube.apply.nginx_alleen_binnen_het_cluster"),
      yaml: [
        "apiVersion: apps/v1",
        "kind: Deployment",
        "metadata:",
        "  name: nginx",
        "spec:",
        "  replicas: 2",
        "  selector:",
        "    matchLabels:",
        "      app.kubernetes.io/name: nginx",
        "  template:",
        "    metadata:",
        "      labels:",
        "        app.kubernetes.io/name: nginx",
        "    spec:",
        "      containers:",
        "        - name: nginx",
        "          image: nginx:1.29",
        "          ports:",
        "            - name: http",
        "              containerPort: 80",
        tr("c.kube.apply.zonder_deze_grenzen_mag_een"),
        "          resources:",
        "            requests:",
        "              cpu: 50m",
        "              memory: 32Mi",
        "            limits:",
        "              memory: 128Mi",
        "---",
        service("nginx"),
        "",
      ].join("\n"),
    },
    {
      id: "uptime-kuma",
      label: tr("c.kube.apply.uptime_kuma_met_een_volume"),
      help: tr("c.kube.apply.uptime_kuma_bewaakt_websites_zijn"),
      yaml: [
        tr("c.kube.apply.uptime_kuma_bewaakt_websites_en"),
        "apiVersion: v1",
        "kind: PersistentVolumeClaim",
        "metadata:",
        "  name: uptime-kuma-data",
        "spec:",
        "  accessModes: [ReadWriteOnce]",
        "  resources:",
        "    requests:",
        "      storage: 1Gi",
        "---",
        "apiVersion: apps/v1",
        "kind: Deployment",
        "metadata:",
        "  name: uptime-kuma",
        "spec:",
        "  replicas: 1",
        tr("c.kube.apply.recreate_stopt_eerst_de_oude"),
        "  strategy:",
        "    type: Recreate",
        "  selector:",
        "    matchLabels:",
        "      app.kubernetes.io/name: uptime-kuma",
        "  template:",
        "    metadata:",
        "      labels:",
        "        app.kubernetes.io/name: uptime-kuma",
        "    spec:",
        "      containers:",
        "        - name: uptime-kuma",
        "          image: louislam/uptime-kuma:2",
        "          ports:",
        "            - name: http",
        "              containerPort: 3001",
        "          volumeMounts:",
        "            - name: data",
        "              mountPath: /app/data",
        "      volumes:",
        "        - name: data",
        "          persistentVolumeClaim:",
        "            claimName: uptime-kuma-data",
        "---",
        service("uptime-kuma"),
        "---",
        ingress("uptime-kuma"),
        "",
      ].join("\n"),
    },
    {
      id: "postgres",
      label: tr("c.kube.apply.postgresql_een_statefulset_met_een"),
      help: tr("c.kube.apply.een_databank_als_statefulset_de"),
      yaml: [
        tr("c.kube.apply.verander_het_wachtwoord_voor_je"),
        "apiVersion: v1",
        "kind: Secret",
        "metadata:",
        "  name: postgres",
        "type: Opaque",
        "stringData:",
        tr("c.kube.apply.postgres_password_verander_mij"),
        "---",
        tr("c.kube.apply.zonder_clusterip_krijgt_elke_pod"),
        "apiVersion: v1",
        "kind: Service",
        "metadata:",
        "  name: postgres",
        "spec:",
        "  clusterIP: None",
        "  selector:",
        "    app.kubernetes.io/name: postgres",
        "  ports:",
        "    - name: postgres",
        "      port: 5432",
        "---",
        "apiVersion: apps/v1",
        "kind: StatefulSet",
        "metadata:",
        "  name: postgres",
        "spec:",
        "  serviceName: postgres",
        "  replicas: 1",
        "  selector:",
        "    matchLabels:",
        "      app.kubernetes.io/name: postgres",
        "  template:",
        "    metadata:",
        "      labels:",
        "        app.kubernetes.io/name: postgres",
        "    spec:",
        "      containers:",
        "        - name: postgres",
        "          image: postgres:18",
        "          ports:",
        "            - name: postgres",
        "              containerPort: 5432",
        "          envFrom:",
        "            - secretRef:",
        "                name: postgres",
        "          volumeMounts:",
        "            - name: data",
        "              mountPath: /var/lib/postgresql",
        tr("c.kube.apply.elke_pod_krijgt_een_eigen"),
        "  volumeClaimTemplates:",
        "    - metadata:",
        "        name: data",
        "      spec:",
        "        accessModes: [ReadWriteOnce]",
        "        resources:",
        "          requests:",
        "            storage: 2Gi",
        "",
      ].join("\n"),
    },
  ];
}

function YamlForm({ id, o }: { id: string; o: KubeOverview }) {
  const [text, setText] = useState("");
  const [ns, setNs] = useState("default");
  const [picked, setPicked] = useState("");
  const learning = useKubeLearning();
  const flow = useApplyFlow(id, text, ns);
  const all = examples(o.vip ?? "");
  const example = all.find((e) => e.id === picked);
  const ownNamespaces = o.namespaces.filter((x) => !systemNamespaces.includes(x) || x === ns);
  const load = async (key: string) => {
    const ex = all.find((e) => e.id === key);
    if (!ex) return;
    const own = text.trim() !== "" && !all.some((e) => e.yaml === text);
    if (own && !await askConfirm(tr("c.kube.apply.de_yaml_in_het_vak"))) return;
    setText(ex.yaml);
    setPicked(ex.id);
  };

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-end gap-3">
        <div>
          <Label htmlFor="yaml-example">{tr("common.voorbeeld_2")}</Label>
          <Select id="yaml-example" className="w-auto" value="" onChange={(e) => load(e.target.value)}>
            <option value="">{tr("c.kube.apply.kies_een_voorbeeld")}</option>
            {all.map((e) => (
              <option key={e.id} value={e.id}>
                {e.label}
              </option>
            ))}
          </Select>
        </div>
        <div>
          <Label htmlFor="yaml-ns">{tr("c.kube.apply.namespace_voor_objecten_zonder_namespace")}</Label>
          <Select id="yaml-ns" className="w-auto" value={ns} onChange={(e) => setNs(e.target.value)}>
            {ownNamespaces.map((x) => (
              <option key={x} value={x}>
                {x}
              </option>
            ))}
          </Select>
        </div>
      </div>
      {learning.on && example && text === example.yaml && (
        <p className="text-sm text-slate-600 dark:text-slate-400">{example.help}</p>
      )}
      <Textarea
        id="yaml-text"
        aria-label="YAML"
        rows={22}
        value={text}
        spellCheck={false}
        wrap="off"
        placeholder={"apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: mijn-app\n…"}
        className="font-mono text-xs leading-relaxed"
        onChange={(e) => setText(e.target.value)}
      />
      <ApplyPanel
        clusterId={id}
        flow={flow}
        yaml={text}
        blocker={text.trim() === "" ? tr("c.kube.apply.plak_yaml_of_kies_een") : null}
      />
    </div>
  );
}

// ---- Controleren en toepassen ----

type Checked = { yaml: string; namespace: string; force: boolean; result: KubeApplyResult; taken: KubeApplyObject[] };

// useApplyFlow houdt bij wat er gecontroleerd is. Een controle geldt
// alleen voor precies die YAML: verandert er iets, dan moet het opnieuw.
// taken zijn de objecten met velden van een ander programma, uit de
// controle zonder overnemen, zodat je ziet wat je overneemt.
export function useApplyFlow(clusterId: string, yaml: string, namespace: string) {
  const preview = useKubeApply(clusterId);
  const apply = useKubeApply(clusterId);
  const [checked, setChecked] = useState<Checked | null>(null);
  const [done, setDone] = useState<KubeApplyResult | null>(null);
  const fresh = checked && checked.yaml === yaml && checked.namespace === namespace ? checked : null;
  const check = (force: boolean) => {
    const taken = force && fresh ? (fresh.force ? fresh.taken : fresh.result.objects.filter((x) => x.conflicts.length > 0)) : [];
    setDone(null);
    apply.reset();
    preview.mutate(
      { yaml, namespace, preview: true, force: force || undefined },
      {
        onSuccess: (result) => setChecked({ yaml, namespace, force, result, taken }),
        onError: () => setChecked(null),
      },
    );
  };
  const run = (confirm: string | undefined) => {
    if (!fresh) return;
    apply.mutate(
      { yaml, namespace, force: fresh.force || undefined, confirm },
      {
        onSuccess: (r) => {
          setDone(r);
          setChecked(null);
        },
      },
    );
  };
  const same = (v: { yaml: string; namespace?: string } | undefined) => v?.yaml === yaml && v?.namespace === namespace;
  return {
    fresh,
    done,
    check,
    run,
    checking: preview.isPending,
    // Het vinkje Overnemen verspringt meteen, ook al loopt de controle nog.
    forcing: preview.isPending && !!preview.variables?.force,
    applying: apply.isPending,
    checkError: same(preview.variables) ? preview.error : null,
    applyError: apply.error,
  };
}

type Tone = "slate" | "green" | "amber" | "red" | "blue";

const actionInfo: Record<KubeApplyObject["action"], { check: string; done: string; tone: Tone }> = {
  create: { check: tr("c.kube.apply.nieuw"), done: tr("common.gemaakt"), tone: "green" },
  update: { check: tr("c.kube.apply.anders"), done: tr("common.bijgewerkt"), tone: "blue" },
  unchanged: { check: tr("c.kube.apply.hetzelfde"), done: tr("c.kube.apply.hetzelfde"), tone: "slate" },
  failed: { check: tr("c.kube.apply.fout"), done: tr("common.mislukt_2"), tone: "red" },
  skipped: { check: tr("c.kube.apply.niet_toegepast"), done: tr("c.kube.apply.niet_toegepast"), tone: "slate" },
};

function summary(r: KubeApplyResult) {
  const count = (a: KubeApplyObject["action"]) => r.objects.filter((x) => x.action === a).length;
  const parts: [number, string][] = [
    [count("create"), r.applied ? "gemaakt" : tr("common.nieuw_2")],
    [count("update"), r.applied ? tr("c.kube.apply.bijgewerkt") : "anders"],
    [count("unchanged"), "hetzelfde"],
    [r.objects.filter((x) => x.action === "failed" && !isConflict(x)).length, tr("c.kube.apply.met_een_fout")],
    [r.objects.filter(isConflict).length, tr("c.kube.apply.met_een_conflict")],
    [count("skipped"), tr("c.kube.apply.niet_toegepast_2")],
  ];
  const n = r.objects.length;
  return `${n} ${n === 1 ? "object" : "objecten"}: ${parts
    .filter(([c]) => c > 0)
    .map(([c, w]) => `${c} ${w}`)
    .join(", ")}`;
}

// isConflict: het object faalde alleen omdat een ander programma velden
// beheert. Dat is geen fout in de YAML.
function isConflict(x: KubeApplyObject) {
  return x.action === "failed" && x.errors.length === 0 && x.conflicts.length > 0;
}

function objectName(x: KubeApplyObject) {
  return `${x.kind} ${x.namespace ? `${x.namespace}/` : ""}${x.name}`;
}

// managerHelp zegt welk programma achter de naam van een field manager zit.
function managerHelp(m: string) {
  if (m === "kubectl-client-side-apply") return tr("c.kube.apply.kubectl_client_side_apply_is");
  if (m === "kubectl-edit") return tr("c.kube.apply.kubectl_edit_is_kubectl_edit");
  if (m === "kubectl" || m.startsWith("kubectl-")) return tr("c.kube.apply.is_kubectl", { m });
  if (m.startsWith("helm")) return tr("c.kube.apply.is_helm", { m });
  return "";
}

export function ApplyPanel({
  clusterId,
  flow,
  yaml,
  blocker,
  url,
  after,
}: {
  clusterId: string;
  flow: ReturnType<typeof useApplyFlow>;
  yaml: string;
  blocker: string | null;
  url?: string;
  after?: ReactNode;
}) {
  const prod = useConfirm(clusterId);
  const fresh = flow.fresh;
  const r = fresh?.result;
  const conflicted = r ? r.objects.filter((x) => x.conflicts.length > 0) : [];
  const hasErrors = !!r && r.objects.some((x) => x.errors.length > 0);
  const canApply = !!r && r.ok && r.changed > 0;

  return (
    <div className="space-y-4 border-t border-slate-200 pt-4 dark:border-slate-800">
      <div className="flex flex-wrap items-center gap-3">
        <Button
          type="button"
          variant={canApply ? "secondary" : "primary"}
          disabled={!!blocker || flow.checking}
          onClick={() => flow.check(false)}
        >
          {flow.checking ? tr("common.controleren") : r ? tr("c.kube.apply.opnieuw_controleren") : tr("c.kube.apply.controleren")}
        </Button>
        <span className="text-sm text-slate-500">
          {blocker ?? (r ? null : tr("c.kube.apply.kubernetes_keurt_alles_met_een"))}
        </span>
      </div>

      {flow.checkError !== null && flow.checkError !== undefined && <ApplyError error={flow.checkError} yaml={yaml} />}

      {r && fresh && (
        <>
          <ResultList clusterId={clusterId} result={r} />
          {conflicted.length > 0 && (
            <Conflicts objects={conflicted} forced={false} busy={flow.checking} forcing={flow.forcing} onForce={flow.check} />
          )}
          {fresh.force && fresh.taken.length > 0 && (
            <Conflicts objects={fresh.taken} forced busy={flow.checking} forcing={flow.forcing} onForce={flow.check} />
          )}
          {r.ok && r.changed === 0 && (
            <Alert kind="info">{tr("c.kube.apply.geen_verschil_alles_staat_al")}</Alert>
          )}
          {hasErrors && (
            <p className="text-sm text-red-700 dark:text-red-300">
              {tr("c.kube.apply.los_de_fouten_op_en")}</p>
          )}
          {canApply && (
            <div className="space-y-3 rounded-md border border-slate-200 bg-white p-4 text-sm dark:border-slate-800 dark:bg-slate-900">
              <p>
                {tr("c.kube.apply.klaar_om_toe_te_passen", { changed: r.changed })}{" "}{r.changed === 1 ? tr("c.kube.apply.object_verandert") : tr("c.kube.apply.objecten_veranderen")}.
                {fresh.force && tr("c.kube.apply.je_neemt_de_velden_hierboven")}
              </p>
              {prod.field}
              <Button
                type="button"
                variant={prod.prod || fresh.force ? "danger" : "primary"}
                disabled={!prod.ok || flow.applying}
                onClick={() => flow.run(prod.confirm)}
              >
                {flow.applying ? tr("common.bezig_3") : fresh.force ? tr("c.kube.apply.toepassen_en_overnemen") : tr("common.toepassen")}
              </Button>
            </div>
          )}
        </>
      )}

      {flow.applyError !== null && flow.applyError !== undefined && <ApplyError error={flow.applyError} yaml={yaml} />}
      {flow.done && <Done clusterId={clusterId} result={flow.done} url={url} after={after} />}
    </div>
  );
}

// ApplyError toont een fout van Controleren of Toepassen. Bij een fout in
// de YAML zelf staan de regels erbij. De parser noemt de regel waar hij
// het blok begon te lezen; de fout zit daar of net eronder.
function ApplyError({ error, yaml }: { error: unknown; yaml: string }) {
  if (error instanceof ApiError && error.code === "yaml") {
    const m = /^regel (\d+)/.exec(error.message);
    const n = m ? Number(m[1]) : 0;
    const lines = yaml.split("\n");
    const near = n > 0 && n <= lines.length ? lines.slice(n - 1, n + 2) : [];
    const width = String(n + near.length - 1).length;
    return (
      <Alert>
        <span className="font-medium">{tr("c.kube.apply.fout_in_de_yaml")}</span> {sentence(error.message)}
        {near.length > 0 && (
          <pre className="mt-2 overflow-x-auto rounded bg-red-100 px-2 py-1 font-mono text-xs dark:bg-red-900/50">
            {near.map((l, i) => `${String(n + i).padStart(width)} | ${l.replace(/\t/g, "→   ")}`).join("\n")}
          </pre>
        )}
        {yaml.includes("\t") && (
          <p className="mt-2 text-xs">{tr("c.kube.apply.er_staat_een_tab_in")}</p>
        )}
      </Alert>
    );
  }
  return <KubeError error={error} />;
}

function ResultList({ clusterId, result, diffs = true }: { clusterId: string; result: KubeApplyResult; diffs?: boolean }) {
  return (
    <div className="space-y-2">
      <p className="text-sm font-medium">{summary(result)}</p>
      <ul className="space-y-2">
        {result.objects.map((x) => (
          <ResultItem
            key={`${x.doc}/${x.kind}/${x.namespace}/${x.name}`}
            clusterId={clusterId}
            x={x}
            applied={result.applied}
            diff={diffs}
          />
        ))}
      </ul>
    </div>
  );
}

function ResultItem({ clusterId, x, applied, diff }: { clusterId: string; x: KubeApplyObject; applied: boolean; diff: boolean }) {
  const info = isConflict(x) ? { check: tr("c.kube.apply.conflict"), done: tr("c.kube.apply.conflict"), tone: "amber" as const } : actionInfo[x.action];
  // Bij controleren bestaat een nieuw object nog niet; een link zou leeg zijn.
  const exists = applied ? x.action !== "failed" && x.action !== "skipped" : x.action === "update" || x.action === "unchanged";
  return (
    <li className="rounded-md border border-slate-200 bg-white px-3 py-2 text-sm dark:border-slate-800 dark:bg-slate-900">
      <div className="flex flex-wrap items-center gap-2">
        <Badge tone={info.tone}>{applied ? info.done : info.check}</Badge>
        <span className="font-medium break-all">
          {exists && x.ref ? (
            <ObjectLink clusterId={clusterId} objRef={x.ref}>
              {objectName(x)}
            </ObjectLink>
          ) : (
            objectName(x)
          )}
        </span>
        <span className="text-xs text-slate-500">
          {x.api_version}
          {x.doc > 0 && ` · document ${x.doc}`}
        </span>
      </div>
      {x.errors.length > 0 && (
        <ul className="mt-2 space-y-1 text-red-700 dark:text-red-300">
          {x.errors.map((e, i) => (
            <li key={i}>
              {e.field && <code className="mr-1.5 rounded bg-red-50 px-1 text-xs dark:bg-red-950">{e.field}</code>}
              {dutch(e.message)}
            </li>
          ))}
        </ul>
      )}
      {x.note && <p className="mt-2 text-xs text-slate-600 dark:text-slate-400">{x.note}</p>}
      {diff &&
        x.diff &&
        (x.action === "update" ? (
          <div className="mt-2">
            <Diff text={x.diff} />
          </div>
        ) : (
          <details className="mt-2">
            <summary className="cursor-pointer text-xs text-slate-600 dark:text-slate-400">
              {tr("c.kube.apply.zoals_kubernetes_het_maakt_met")}</summary>
            <div className="mt-2">
              <Diff text={x.diff} />
            </div>
          </details>
        ))}
    </li>
  );
}

function Conflicts({
  objects,
  forced,
  busy,
  forcing,
  onForce,
}: {
  objects: KubeApplyObject[];
  forced: boolean;
  busy: boolean;
  forcing: boolean;
  onForce: (force: boolean) => void;
}) {
  const managers = [...new Set(objects.flatMap((x) => x.conflicts.map((c) => c.manager)))];
  const help = managers.map(managerHelp).filter(Boolean).join(" ");
  return (
    <div className="space-y-2 rounded-md border border-amber-200 bg-amber-50 px-4 py-3 text-sm text-amber-950 dark:border-amber-900 dark:bg-amber-950/40 dark:text-amber-100">
      <p className="font-medium">
        {forced ? tr("c.kube.apply.je_neemt_deze_velden_over") : tr("c.kube.apply.een_ander_programma_beheert_velden")}
      </p>
      <ul className="space-y-1">
        {objects.flatMap((x) =>
          x.conflicts.map((c) => (
            <li key={`${objectName(x)}/${c.field}`}>
              {objectName(x)}: <code className="text-xs">{c.field}</code> {" "}{tr("common.van")}{" "}
              <strong>{c.manager || tr("c.kube.apply.een_ander_programma")}</strong>
            </li>
          )),
        )}
      </ul>
      <p className="text-xs leading-relaxed">
        {tr("c.kube.apply.kubernetes_onthoudt_per_veld_welk", { help })}</p>
      <label className="flex cursor-pointer items-start gap-2">
        <input
          type="checkbox"
          className="mt-0.5 size-4"
          checked={busy ? forcing : forced}
          disabled={busy}
          onChange={(e) => onForce(e.target.checked)}
        />
        <span>{forced ? tr("c.kube.apply.velden_overnemen") : tr("c.kube.apply.velden_overnemen_controleren_toont_dan")}</span>
      </label>
    </div>
  );
}

function Done({
  clusterId,
  result,
  url,
  after,
}: {
  clusterId: string;
  result: KubeApplyResult;
  url?: string;
  after?: ReactNode;
}) {
  if (!result.ok) {
    return (
      <div className="space-y-3">
        <Alert>{tr("c.kube.apply.toepassen_stopte_bij_een_fout")}</Alert>
        <ResultList clusterId={clusterId} result={result} diffs={false} />
      </div>
    );
  }
  return (
    <Alert kind="success">
      <div className="space-y-2">
        <p className="font-medium">{tr("c.kube.apply.toegepast", { summary: summary(result) })}</p>
        <ul className="space-y-0.5">
          {result.objects.map((x) => (
            <li key={`${x.doc}/${x.kind}/${x.namespace}/${x.name}`}>
              {x.ref ? (
                <ObjectLink clusterId={clusterId} objRef={x.ref}>
                  {objectName(x)}
                </ObjectLink>
              ) : (
                objectName(x)
              )}
            </li>
          ))}
        </ul>
        {url && (
          <p>
            {tr("common.open")}{" "}
            <a href={`http://${url}`} target="_blank" rel="noreferrer" className="font-medium underline">
              {tr("c.kube.apply.http", { url })}</a>{" "}
            {tr("c.kube.apply.zodra_de_pods_draaien_bij")}</p>
        )}
        {after}
      </div>
    </Alert>
  );
}
