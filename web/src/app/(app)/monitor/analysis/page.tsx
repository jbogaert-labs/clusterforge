"use client";

import { useState } from "react";
import {
  Empty,
  QueryState,
  tableClass,
  tdClass,
  thClass,
} from "@/components/inventory/bits";
import { ItemGraph } from "@/components/monitor/ItemGraph";
import { Tabs } from "@/components/Tabs";
import {
  Alert,
  Badge,
  Button,
  Card,
  Field,
  Input,
  PageHeader,
  Select,
} from "@/components/ui";
import {
  useMonAnalysis,
  useMonCorrelation,
  useMonHosts,
  useMonRelatedProblems,
  type MonAnalysisInput,
  type MonCorrelationInput,
} from "@/lib/monitor";
import { fmtLocale, tr } from "@/lib/tr";

// Monitoring: data analysis. Anomalies (values far from what the item
// usually does at that hour), forecasts (where a trend is heading and when
// it hits 100% or 0) and correlation (which items change together, and
// which problems open together). Read-only, on request.

type Tab = "anomalies" | "forecasts" | "correlation" | "problems";
type Ref = { host: string; hostName: string; key: string; units: string };

function num(v: number, units = ""): string {
  const s = v.toLocaleString(fmtLocale(), {
    maximumFractionDigits: Math.abs(v) < 10 ? 2 : 1,
  });
  return units ? `${s} ${units}` : s;
}

function when(t: string): string {
  return new Date(t).toLocaleString(fmtLocale(), {
    dateStyle: "short",
    timeStyle: "short",
  });
}

function lagText(sec: number): string {
  if (sec === 0) return tr("p.monitor.an_lag_none");
  const m = Math.round(Math.abs(sec) / 60);
  const d = m >= 60 ? `${Math.round(m / 6) / 10} h` : `${m} min`;
  return sec > 0
    ? tr("p.monitor.an_lag_after", { d })
    : tr("p.monitor.an_lag_before", { d });
}

export default function MonitorAnalysisPage() {
  const hosts = useMonHosts();
  const [tab, setTab] = useState<Tab>("anomalies");
  const [range, setRange] = useState("7d");
  const [host, setHost] = useState("");
  const [key, setKey] = useState("");
  const [sens, setSens] = useState("4");
  const [horizon, setHorizon] = useState("30");
  const [input, setInput] = useState<MonAnalysisInput | null>({
    range: "7d",
  });
  const [graph, setGraph] = useState<Ref | null>(null);
  const [corr, setCorr] = useState<Ref | null>(null);

  const run = () =>
    setInput({
      range: range as MonAnalysisInput["range"],
      host_ids: host ? [host] : undefined,
      key: key.trim() || undefined,
      sensitivity: Number(sens),
      horizon_days: Number(horizon),
    });
  const relate = (r: Ref) => {
    setCorr(r);
    setTab("correlation");
  };

  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.monitor.an_title")}
        description={tr("p.monitor.an_desc")}
      />
      <Card>
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-6">
          <Field label={tr("p.monitor.an_range")} htmlFor="an-range">
            <Select
              id="an-range"
              value={range}
              onChange={(e) => setRange(e.target.value)}
            >
              {["1d", "7d", "30d", "90d"].map((r) => (
                <option key={r} value={r}>
                  {tr(`p.monitor.an_range_${r}`)}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={tr("p.monitor.an_host")} htmlFor="an-host">
            <Select
              id="an-host"
              value={host}
              onChange={(e) => setHost(e.target.value)}
            >
              <option value="">{tr("p.monitor.an_all_hosts")}</option>
              {(hosts.data ?? []).map((h) => (
                <option key={h.id} value={h.id}>
                  {h.name}
                </option>
              ))}
            </Select>
          </Field>
          <Field
            label={tr("p.monitor.an_key")}
            htmlFor="an-key"
            hint={tr("p.monitor.an_key_hint")}
          >
            <Input
              id="an-key"
              value={key}
              placeholder="system.cpu.*"
              onChange={(e) => setKey(e.target.value)}
            />
          </Field>
          <Field label={tr("p.monitor.an_sensitivity")} htmlFor="an-sens">
            <Select
              id="an-sens"
              value={sens}
              onChange={(e) => setSens(e.target.value)}
            >
              <option value="3">{tr("p.monitor.an_sens_high")}</option>
              <option value="4">{tr("p.monitor.an_sens_normal")}</option>
              <option value="6">{tr("p.monitor.an_sens_low")}</option>
            </Select>
          </Field>
          <Field label={tr("p.monitor.an_horizon")} htmlFor="an-hor">
            <Select
              id="an-hor"
              value={horizon}
              onChange={(e) => setHorizon(e.target.value)}
            >
              {["7", "30", "90", "365"].map((d) => (
                <option key={d} value={d}>
                  {tr("p.monitor.an_days", { n: d })}
                </option>
              ))}
            </Select>
          </Field>
          <div className="flex items-end">
            <Button onClick={run}>{tr("p.monitor.an_run")}</Button>
          </div>
        </div>
      </Card>
      <Tabs
        value={tab}
        onChange={setTab}
        tabs={[
          { key: "anomalies", label: tr("p.monitor.an_tab_anomalies") },
          { key: "forecasts", label: tr("p.monitor.an_tab_forecasts") },
          { key: "correlation", label: tr("p.monitor.an_tab_correlation") },
          { key: "problems", label: tr("p.monitor.an_tab_problems") },
        ]}
      />
      {(tab === "anomalies" || tab === "forecasts") && (
        <Findings
          input={input}
          tab={tab}
          onGraph={setGraph}
          onRelate={relate}
        />
      )}
      {tab === "correlation" && (
        <CorrelationView target={corr} range={range} onGraph={setGraph} />
      )}
      {tab === "problems" && <RelatedProblems />}
      <p className="text-sm text-slate-500">{tr("p.monitor.an_how")}</p>
      {graph && (
        <ItemGraph
          host={graph.host}
          hostName={graph.hostName}
          itemKey={graph.key}
          units={graph.units}
          onClose={() => setGraph(null)}
        />
      )}
    </div>
  );
}

function Findings({
  input,
  tab,
  onGraph,
  onRelate,
}: {
  input: MonAnalysisInput | null;
  tab: "anomalies" | "forecasts";
  onGraph: (r: Ref) => void;
  onRelate: (r: Ref) => void;
}) {
  const q = useMonAnalysis(input);
  const res = q.data;
  return (
    <Card>
      <QueryState q={q}>
        {res && (
          <div className="space-y-3">
            <p className="text-sm text-slate-500">
              {tr("p.monitor.an_summary", {
                n: res.series,
                from: when(res.from),
                to: when(res.to),
              })}
            </p>
            {res.truncated && (
              <Alert kind="info">{tr("p.monitor.an_truncated")}</Alert>
            )}
            {tab === "anomalies" &&
              (res.anomalies.length === 0 ? (
                <Empty>{tr("p.monitor.an_no_anomalies")}</Empty>
              ) : (
                <div className="overflow-x-auto">
                  <table className={tableClass}>
                    <thead>
                      <tr>
                        <th className={thClass}>{tr("p.monitor.an_when")}</th>
                        <th className={thClass}>{tr("p.monitor.an_item")}</th>
                        <th className={thClass}>{tr("p.monitor.an_value")}</th>
                        <th className={thClass}>
                          {tr("p.monitor.an_expected")}
                        </th>
                        <th className={thClass}>{tr("p.monitor.an_score")}</th>
                        <th className={thClass} />
                      </tr>
                    </thead>
                    <tbody>
                      {res.anomalies.map((a) => {
                        const ref = {
                          host: a.host_id,
                          hostName: a.host,
                          key: a.key,
                          units: a.units,
                        };
                        return (
                          <tr key={`${a.host_id}-${a.key}-${a.at}`}>
                            <td className={tdClass}>{when(a.at)}</td>
                            <td className={tdClass}>
                              <div className="font-medium">{a.host}</div>
                              <div className="text-xs text-slate-500">
                                {a.name}
                              </div>
                            </td>
                            <td className={tdClass}>{num(a.value, a.units)}</td>
                            <td className={tdClass}>
                              {num(a.expected, a.units)}
                              <div className="text-xs text-slate-500">
                                {tr(`p.monitor.an_seasonal_${a.seasonal}`)}
                              </div>
                            </td>
                            <td className={tdClass}>
                              <Badge
                                tone={Math.abs(a.score) >= 8 ? "red" : "amber"}
                              >
                                {a.score > 0 ? "+" : ""}
                                {num(a.score)}σ
                              </Badge>
                            </td>
                            <RowActions
                              r={ref}
                              onGraph={onGraph}
                              onRelate={onRelate}
                            />
                          </tr>
                        );
                      })}
                    </tbody>
                  </table>
                </div>
              ))}
            {tab === "forecasts" &&
              (res.forecasts.length === 0 ? (
                <Empty>{tr("p.monitor.an_no_forecasts")}</Empty>
              ) : (
                <div className="overflow-x-auto">
                  <table className={tableClass}>
                    <thead>
                      <tr>
                        <th className={thClass}>{tr("p.monitor.an_item")}</th>
                        <th className={thClass}>{tr("p.monitor.an_now")}</th>
                        <th className={thClass}>
                          {tr("p.monitor.an_per_day")}
                        </th>
                        <th className={thClass}>
                          {tr("p.monitor.an_predicted", {
                            n: input?.horizon_days ?? 30,
                          })}
                        </th>
                        <th className={thClass}>{tr("p.monitor.an_limit")}</th>
                        <th className={thClass}>{tr("p.monitor.an_fit")}</th>
                        <th className={thClass} />
                      </tr>
                    </thead>
                    <tbody>
                      {res.forecasts.map((f) => (
                        <tr key={`${f.host_id}-${f.key}`}>
                          <td className={tdClass}>
                            <div className="font-medium">{f.host}</div>
                            <div className="text-xs text-slate-500">
                              {f.name}
                            </div>
                          </td>
                          <td className={tdClass}>{num(f.current, f.units)}</td>
                          <td className={tdClass}>
                            {f.slope_per_day > 0 ? "+" : ""}
                            {num(f.slope_per_day, f.units)}
                          </td>
                          <td className={tdClass}>
                            {num(f.predicted, f.units)}
                          </td>
                          <td className={tdClass}>
                            {f.days_left != null && f.limit != null ? (
                              <Badge tone={f.days_left <= 7 ? "red" : "amber"}>
                                {tr("p.monitor.an_reaches", {
                                  limit: num(f.limit, f.units),
                                  n: num(f.days_left),
                                })}
                              </Badge>
                            ) : (
                              "—"
                            )}
                          </td>
                          <td className={tdClass}>{Math.round(f.r2 * 100)}%</td>
                          <RowActions
                            r={{
                              host: f.host_id,
                              hostName: f.host,
                              key: f.key,
                              units: f.units,
                            }}
                            onGraph={onGraph}
                            onRelate={onRelate}
                          />
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              ))}
          </div>
        )}
      </QueryState>
    </Card>
  );
}

function RowActions({
  r,
  onGraph,
  onRelate,
}: {
  r: Ref;
  onGraph: (r: Ref) => void;
  onRelate: (r: Ref) => void;
}) {
  return (
    <td className={`${tdClass} whitespace-nowrap text-right`}>
      <Button variant="ghost" onClick={() => onGraph(r)}>
        {tr("p.monitor.an_graph")}
      </Button>
      <Button variant="ghost" onClick={() => onRelate(r)}>
        {tr("p.monitor.an_relate")}
      </Button>
    </td>
  );
}

function CorrelationView({
  target,
  range,
  onGraph,
}: {
  target: Ref | null;
  range: string;
  onGraph: (r: Ref) => void;
}) {
  const [within, setWithin] = useState<"all" | "host">("all");
  const input: MonCorrelationInput | null = target
    ? {
        host_id: target.host,
        key: target.key,
        range: range as MonCorrelationInput["range"],
        within,
      }
    : null;
  const q = useMonCorrelation(input);
  if (!target) {
    return (
      <Card>
        <Empty>{tr("p.monitor.an_pick_item")}</Empty>
      </Card>
    );
  }
  return (
    <Card
      title={tr("p.monitor.an_corr_title", {
        host: target.hostName,
        key: target.key,
      })}
    >
      <div className="mb-3 flex flex-wrap items-end gap-3">
        <Field label={tr("p.monitor.an_within")} htmlFor="an-within">
          <Select
            id="an-within"
            value={within}
            onChange={(e) => setWithin(e.target.value as "all" | "host")}
          >
            <option value="all">{tr("p.monitor.an_within_all")}</option>
            <option value="host">{tr("p.monitor.an_within_host")}</option>
          </Select>
        </Field>
      </div>
      <QueryState q={q}>
        {q.data &&
          (q.data.items.length === 0 ? (
            <Empty>
              {tr("p.monitor.an_no_correlation", { n: q.data.compared })}
            </Empty>
          ) : (
            <div className="overflow-x-auto">
              <p className="mb-2 text-sm text-slate-500">
                {tr("p.monitor.an_compared", { n: q.data.compared })}
              </p>
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("p.monitor.an_item")}</th>
                    <th className={thClass}>{tr("p.monitor.an_r")}</th>
                    <th className={thClass}>{tr("p.monitor.an_lag")}</th>
                    <th className={thClass} />
                  </tr>
                </thead>
                <tbody>
                  {q.data.items.map((c) => (
                    <tr key={`${c.host_id}-${c.key}`}>
                      <td className={tdClass}>
                        <div className="font-medium">{c.host}</div>
                        <div className="text-xs text-slate-500">{c.name}</div>
                      </td>
                      <td className={tdClass}>
                        <Badge tone={Math.abs(c.r) >= 0.8 ? "blue" : "slate"}>
                          {c.r > 0 ? "+" : ""}
                          {num(c.r)}
                        </Badge>
                        <div className="text-xs text-slate-500">
                          {tr(
                            c.r > 0
                              ? "p.monitor.an_r_same"
                              : "p.monitor.an_r_opposite",
                          )}
                        </div>
                      </td>
                      <td className={tdClass}>{lagText(c.lag)}</td>
                      <td className={`${tdClass} text-right`}>
                        <Button
                          variant="ghost"
                          onClick={() =>
                            onGraph({
                              host: c.host_id,
                              hostName: c.host,
                              key: c.key,
                              units: c.units,
                            })
                          }
                        >
                          {tr("p.monitor.an_graph")}
                        </Button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          ))}
      </QueryState>
    </Card>
  );
}

function RelatedProblems() {
  const [range, setRange] = useState("30d");
  const [win, setWin] = useState(5);
  const q = useMonRelatedProblems(range, win);
  return (
    <Card title={tr("p.monitor.an_pairs_title")}>
      <div className="mb-3 flex flex-wrap items-end gap-3">
        <Field label={tr("p.monitor.an_range")} htmlFor="an-prange">
          <Select
            id="an-prange"
            value={range}
            onChange={(e) => setRange(e.target.value)}
          >
            {["7d", "30d", "90d"].map((r) => (
              <option key={r} value={r}>
                {tr(`p.monitor.an_range_${r}`)}
              </option>
            ))}
          </Select>
        </Field>
        <Field label={tr("p.monitor.an_window")} htmlFor="an-win">
          <Select
            id="an-win"
            value={String(win)}
            onChange={(e) => setWin(Number(e.target.value))}
          >
            {[1, 5, 15, 60].map((m) => (
              <option key={m} value={m}>
                {tr("p.monitor.an_minutes", { n: m })}
              </option>
            ))}
          </Select>
        </Field>
      </div>
      <QueryState q={q}>
        {q.data &&
          (q.data.length === 0 ? (
            <Empty>{tr("p.monitor.an_no_pairs")}</Empty>
          ) : (
            <div className="overflow-x-auto">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("p.monitor.an_first")}</th>
                    <th className={thClass}>{tr("p.monitor.an_then")}</th>
                    <th className={thClass}>{tr("p.monitor.an_together")}</th>
                  </tr>
                </thead>
                <tbody>
                  {q.data.map((p) => (
                    <tr
                      key={`${p.first_host}-${p.first}-${p.second_host}-${p.second}`}
                    >
                      <td className={tdClass}>
                        <div className="font-medium">{p.first}</div>
                        <div className="text-xs text-slate-500">
                          {p.first_host}
                        </div>
                      </td>
                      <td className={tdClass}>
                        <div className="font-medium">{p.second}</div>
                        <div className="text-xs text-slate-500">
                          {p.second_host}
                        </div>
                      </td>
                      <td className={tdClass}>
                        {tr("p.monitor.an_together_n", {
                          n: p.together,
                          of: p.first_count,
                          pct: Math.round(p.confidence * 100),
                        })}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          ))}
      </QueryState>
    </Card>
  );
}
