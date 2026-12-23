import type { AttentionItem } from "@/lib/attention";
import { tr, fmtLocale } from "@/lib/tr";

// Backlog 48: zoeken en groeperen in "Wat moet ik doen". Het onderwerp komt
// uit de link van de regel: die wijst naar de pagina waar je het oplost.

const topics: [prefix: string, label: string][] = [
  ["/clusters", tr("common.clusters")],
  ["/nodes", tr("common.nodes")],
  ["/back-ups", tr("common.back_ups")],
  ["/pbs", tr("common.back_ups")],
  ["/databases", tr("common.databases")],
  ["/updates", tr("common.updates")],
  ["/onderhoud", tr("l.attentiongroup.onderhoud_en_capaciteit")],
  ["/incidenten", tr("common.incidenten")],
  ["/kwetsbaarheden", tr("common.beveiliging")],
  ["/firewall", tr("common.beveiliging")],
  ["/logboek", tr("common.beveiliging")],
  ["/crowdsec", tr("common.beveiliging")],
  ["/soc", tr("common.beveiliging")],
  ["/certificaten", tr("common.certificaten")],
  ["/zabbix", tr("l.attentiongroup.bewaking")],
  ["/monitoring", tr("l.attentiongroup.bewaking")],
  ["/logs", tr("l.attentiongroup.bewaking")],
  ["/proxmox", tr("common.proxmox")],
  ["/instellingen", tr("common.instellingen")],
  ["/taken", tr("common.taken")],
];

export function attentionTopic(it: AttentionItem): string {
  const path = it.href.split(/[?#]/)[0];
  for (const [p, label] of topics) {
    if (path === p || path.startsWith(p + "/")) return label;
  }
  return tr("l.attentiongroup.overige");
}

// matches zoekt in titel, detail en uitleg, zonder hoofdletters of accenten.
export function attentionMatches(it: AttentionItem, query: string): boolean {
  const q = fold(query.trim());
  if (!q) return true;
  const hay = fold(
    [it.title, it.detail ?? "", it.help ?? "", attentionTopic(it)].join(" "),
  );
  return q.split(/\s+/).every((w) => hay.includes(w));
}

function fold(s: string) {
  return s.normalize("NFD").replace(/[̀-ͯ]/g, "").toLowerCase();
}

// byTopic groepeert op onderwerp; groepen met iets roods eerst, dan op naam.
export function attentionByTopic(
  items: AttentionItem[],
): { topic: string; items: AttentionItem[] }[] {
  const m = new Map<string, AttentionItem[]>();
  for (const it of items) {
    const t = attentionTopic(it);
    m.set(t, [...(m.get(t) ?? []), it]);
  }
  const red = (l: AttentionItem[]) => l.some((i) => i.tone === "red");
  return [...m.entries()]
    .map(([topic, list]) => ({
      topic,
      items: [
        ...list.filter((i) => i.tone === "red"),
        ...list.filter((i) => i.tone !== "red"),
      ],
    }))
    .sort(
      (a, b) =>
        Number(red(b.items)) - Number(red(a.items)) ||
        a.topic.localeCompare(b.topic, "nl"),
    );
}

// attentionText maakt van de lijst platte tekst voor een ticket of chat
// (backlog 60): rood eerst, met detail, sinds wanneer en het adres.
export function attentionText(
  items: AttentionItem[],
  origin: string,
  now = Date.now(),
): string {
  const red = items.filter((i) => i.tone === "red");
  const rest = items.filter((i) => i.tone !== "red");
  const line = (it: AttentionItem) => {
    const parts = [`${it.tone === "red" ? tr("l.attentiongroup.red") : tr("l.attentiongroup.orange")} ${it.title}`];
    if (it.detail) parts.push(`  ${it.detail}`);
    const extra: string[] = [];
    if (it.since)
      extra.push(
        tr("l.attention.open_sinds", { v: new Date(it.since).toLocaleString(fmtLocale(), { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" }) }),
      );
    if (it.href) extra.push(origin + it.href);
    if (extra.length) parts.push(`  ${extra.join(" · ")}`);
    return parts.join("\n");
  };
  const head = tr("l.attentiongroup.wat_moet_ik_doen_rood", { v: new Date(now).toLocaleString(fmtLocale(), { dateStyle: "short", timeStyle: "short" }), count: red.length, count2: rest.length });
  return [head, "", ...[...red, ...rest].map(line)].join("\n");
}
