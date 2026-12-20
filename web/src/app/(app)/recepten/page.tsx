"use client";

import { askConfirm } from "@/components/Confirm";
import { useRouter, useSearchParams } from "next/navigation";
import { Suspense, useState } from "react";
import { Alert, Badge, Button, Card, PageHeader, Select, cx } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { useIsAdmin } from "@/lib/inventory";
import {
  healthLabel,
  needLabel,
  stepKinds,
  useDeleteRecipeVersion,
  useRecipeCheck,
  useRecipeExamples,
  useRecipeVersion,
  useRecipes,
  useSaveRecipe,
  type RecipeCheck,
  type RecipeParsed,
} from "@/lib/recipes";
import { tr } from "@/lib/tr";

export default function RecipesPage() {
  return (
    <Suspense>
      <Recipes />
    </Suspense>
  );
}

function Recipes() {
  const search = useSearchParams();
  const router = useRouter();
  const name = search.get("naam");
  const version = search.get("versie");
  const recipes = useRecipes();
  const examples = useRecipeExamples();
  const current = useRecipeVersion(name, version);
  const isAdmin = useIsAdmin();
  const save = useSaveRecipe();
  const remove = useDeleteRecipeVersion();
  const [source, setSource] = useState("");
  const [loadedFor, setLoadedFor] = useState<string | null>(null);
  const [saved, setSaved] = useState<string | null>(null);
  const check = useRecipeCheck(source);

  // Een gekozen versie in de editor zetten, één keer per keuze.
  const key = name && version ? `${name}@${version}` : null;
  // (state bijwerken tijdens het renderen, zoals React aanraadt voor een
  // waarde die van een andere afhangt)
  if (key && current.data && current.data.name === name && current.data.version === version && loadedFor !== key) {
    setSource(current.data.source);
    setLoadedFor(key);
  }

  const open = (n: string, v: string) => {
    setSaved(null);
    save.reset();
    router.push(`/recepten?naam=${encodeURIComponent(n)}&versie=${encodeURIComponent(v)}`);
  };
  const startNew = (text: string) => {
    setSaved(null);
    save.reset();
    setLoadedFor(null);
    router.push("/recepten");
    setSource(text);
  };
  const onSave = () => {
    setSaved(null);
    save.mutate(source, {
      onSuccess: (v) => {
        setSaved(tr("p.recepten.bewaard_als", { name: v.name, version: v.version }));
        setLoadedFor(`${v.name}@${v.version}`);
        router.push(`/recepten?naam=${encodeURIComponent(v.name)}&versie=${encodeURIComponent(v.version)}`);
      },
    });
  };
  const versions = recipes.data?.find((r) => r.name === name)?.versions ?? [];
  const dirty = !!current.data && key === loadedFor && source !== current.data.source;

  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.recepten.recepten")}
        description={tr("p.recepten.hoe_software_op_de_nodes")}
      />
      <div className="grid gap-6 lg:grid-cols-[16rem_1fr]">
        <div className="space-y-4">
          <Card title={tr("p.recepten.jouw_recepten")}>
            {recipes.data?.length === 0 && <p className="text-sm text-slate-500">{tr("p.recepten.nog_geen_recepten_bewaard")}</p>}
            <ul className="space-y-1 text-sm">
              {recipes.data?.map((r) => (
                <li key={r.name}>
                  <button
                    type="button"
                    onClick={() => open(r.name, r.versions[0])}
                    className={cx(
                      "w-full rounded px-2 py-1 text-left hover:bg-slate-100 dark:hover:bg-slate-800",
                      r.name === name && "bg-slate-100 font-medium dark:bg-slate-800",
                    )}
                  >
                    {r.name} <span className="text-xs text-slate-500">{r.versions[0]}</span>
                  </button>
                </li>
              ))}
            </ul>
          </Card>
          <Card title={tr("p.recepten.beginnen")}>
            <div className="flex flex-col gap-2">
              <Button variant="secondary" onClick={() => startNew(tr("p.recepten.recipe_mijn_app_1_0"))}>
                {tr("p.recepten.leeg_recept")}</Button>
              {examples.data?.map((e) => (
                <Button key={e.name} variant="secondary" onClick={() => startNew(e.source)}>
                  {tr("p.recepten.voorbeeld", { title: e.title })}</Button>
              ))}
            </div>
          </Card>
        </div>

        <div className="space-y-4">
          <Card
            title={
              <span className="flex flex-wrap items-center justify-between gap-2">
                <span className="flex items-center gap-2">
                  {name ?? tr("p.recepten.nieuw_recept")}
                  {versions.length > 0 && (
                    <Select aria-label={tr("common.versie")} value={version ?? ""} onChange={(e) => open(name!, e.target.value)} className="w-auto py-1">
                      {versions.map((v) => (
                        <option key={v} value={v}>
                          {v}
                        </option>
                      ))}
                    </Select>
                  )}
                  {dirty && <Badge tone="amber">{tr("common.gewijzigd")}</Badge>}
                </span>
                {isAdmin && (
                  <span className="flex gap-2">
                    {name && version && !dirty && (
                      <Button
                        variant="secondary-danger"
                        disabled={remove.isPending}
                        onClick={async () => {
                          if (await askConfirm(tr("p.recepten.versie_van_verwijderen", { version, name }))) {
                            remove.mutate({ name, version }, { onSuccess: () => startNew("") });
                          }
                        }}
                      >
                        {tr("p.recepten.versie_verwijderen")}</Button>
                    )}
                    <Button onClick={onSave} disabled={save.isPending || !check.data?.ok || source.trim() === ""}>
                      {tr("common.bewaren_2")}</Button>
                  </span>
                )}
              </span>
            }
          >
            {dirty && (
              <p className="mb-2 text-xs text-slate-500">
                {tr("p.recepten.een_bewaarde_versie_verandert_niet")}</p>
            )}
            <textarea
              aria-label={tr("p.recepten.recept")}
              value={source}
              onChange={(e) => setSource(e.target.value)}
              spellCheck={false}
              readOnly={!isAdmin}
              rows={Math.max(16, Math.min(40, source.split("\n").length + 2))}
              className="w-full rounded-md border border-slate-300 bg-white p-3 font-mono text-xs leading-5 dark:border-slate-700 dark:bg-slate-950"
              placeholder={tr("p.recepten.recipe_mijn_app_1_0_2")}
            />
            {save.error && (
              <div className="mt-2">
                <Alert>{save.error instanceof ApiError ? save.error.message : tr("p.recepten.bewaren_mislukte")}</Alert>
              </div>
            )}
            {saved && (
              <div className="mt-2">
                <Alert kind="success">{saved}</Alert>
              </div>
            )}
          </Card>
          {source.trim() !== "" && check.data && <CheckView check={check.data} />}
        </div>
      </div>
    </div>
  );
}

function CheckView({ check }: { check: RecipeCheck }) {
  return (
    <>
      {check.diagnostics.length > 0 && (
        <Card title={check.ok ? tr("p.recepten.waarschuwingen") : tr("p.recepten.fouten")}>
          <ul className="space-y-1 text-sm">
            {check.diagnostics.map((d, i) => (
              <li key={i} className="flex gap-2">
                <Badge tone={d.warning ? "amber" : "red"}>{tr("p.recepten.regel", { line: d.line })}</Badge>
                <span>{d.message}</span>
              </li>
            ))}
          </ul>
        </Card>
      )}
      {check.recipe && <Plan recipe={check.recipe} />}
    </>
  );
}

function Plan({ recipe }: { recipe: RecipeParsed }) {
  return (
    <Card title={tr("p.recepten.wat_de_agent_doet")}>
      <dl className="grid gap-x-6 gap-y-2 text-sm sm:grid-cols-[10rem_1fr]">
        <dt className="text-slate-500">{tr("p.recepten.recept")}</dt>
        <dd>
          {tr("p.recepten.op", { name: recipe.name, version: recipe.version, from: recipe.from })}</dd>
        <dt className="text-slate-500">{tr("p.recepten.clusterservices")}</dt>
        <dd>{recipe.needs.length ? recipe.needs.map(needLabel).join(", ") : tr("common.geen_2")}</dd>
        {recipe.db_config.length > 0 && (
          <>
            <dt className="text-slate-500">{tr("p.recepten.database_instellingen")}</dt>
            <dd>
              {recipe.db_config.map((d) => (
                <span key={d.key} className="mr-3">
                  <code>
                    {d.key} = {d.value}
                  </code>
                  {d.min && <span className="text-slate-500"> {" "}{tr("p.recepten.minstens")}</span>}
                </span>
              ))}
            </dd>
          </>
        )}
        {recipe.params.length > 0 && (
          <>
            <dt className="text-slate-500">{tr("p.recepten.vraagt")}</dt>
            <dd>
              {recipe.params.map((p) => (
                <span key={p.name} className="mr-2">
                  <code>{p.name}</code> <span className="text-slate-500">({p.type === "secret" ? tr("p.recepten.geheim_clusterforge_maakt_het") : p.type})</span>
                </span>
              ))}
            </dd>
          </>
        )}
      </dl>
      {recipe.roles.map((role) => (
        <div key={role.name} className="mt-4">
          {recipe.roles.length > 1 || role.name ? (
            <h3 className="mb-2 text-sm font-medium">{tr("common.rol")}{" "}{role.name || tr("p.recepten.waar_je_het_recept_aan")}</h3>
          ) : null}
          <ol className="space-y-1 text-sm">
            {role.steps.map((s, i) => (
              <li key={i} className="flex flex-wrap items-baseline gap-2">
                <span className="w-6 text-right text-xs text-slate-500">{i + 1}.</span>
                <Badge>{stepKinds[s.kind] ?? s.kind}</Badge>
                <span>{s.title}</span>
                {s.once ? <Badge tone="blue">{tr("p.recepten.een_node")}</Badge> : <Badge tone="slate">{tr("p.recepten.elke_node")}</Badge>}
                {s.secret && <Badge tone="amber">{tr("p.recepten.geheim")}</Badge>}
                {notifies(s.spec).length > 0 && (
                  <span className="text-xs text-slate-500">{tr("p.recepten.herstart_bij_wijziging", { notifies: notifies(s.spec).join(", ") })}</span>
                )}
                <span className="text-xs text-slate-500 dark:text-slate-400">{tr("p.recepten.regel", { line: s.line })}</span>
              </li>
            ))}
          </ol>
          {role.health.length > 0 && (
            <p className="mt-2 text-sm text-slate-600 dark:text-slate-400">
              {tr("p.recepten.gezond_als", { v: role.health.map(healthLabel).join("; ") })}</p>
          )}
        </div>
      ))}
    </Card>
  );
}

// notifies geeft de diensten die herstarten als de stap iets veranderde.
function notifies(spec: Record<string, unknown>): string[] {
  for (const v of Object.values(spec)) {
    const n = (v as { notify?: string[] } | null)?.notify;
    if (Array.isArray(n)) return n.map((x) => x.split(":")[1]);
  }
  return [];
}
