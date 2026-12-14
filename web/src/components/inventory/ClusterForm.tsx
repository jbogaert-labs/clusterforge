"use client";

import { useState, type FormEvent } from "react";
import { Alert, Button, Field, Input, Select, Textarea } from "@/components/ui";
import {
  clusterTypes,
  environments,
  parseTags,
  useUsers,
  type ClusterDetail,
  type ClusterInput,
  type ClusterType,
  type Environment,
} from "@/lib/inventory";
import { tr } from "@/lib/tr";

// slugify maakt een voorstel voor de slug op basis van de naam.
export function slugify(s: string) {
  return s
    .toLowerCase()
    .normalize("NFKD")
    .replace(/[̀-ͯ]/g, "")
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 63);
}

export function ClusterForm({
  initial,
  gitManaged = false,
  submitLabel,
  onSubmit,
  onCancel,
}: {
  initial?: ClusterDetail;
  // gitManaged: het cluster komt uit Git; alleen de owners zijn hier te wijzigen.
  gitManaged?: boolean;
  submitLabel: string;
  onSubmit: (v: ClusterInput) => Promise<unknown>;
  onCancel?: () => void;
}) {
  const users = useUsers();
  const [name, setName] = useState(initial?.name ?? "");
  const [slug, setSlug] = useState(initial?.slug ?? "");
  const [slugTouched, setSlugTouched] = useState(initial !== undefined);
  const [type, setType] = useState<ClusterType>(initial?.type ?? "keepalived");
  const [environment, setEnvironment] = useState<Environment>(initial?.environment ?? "lab");
  const [description, setDescription] = useState(initial?.description ?? "");
  const [gitRepoUrl, setGitRepoUrl] = useState(initial?.git_repo_url ?? "");
  const [tags, setTags] = useState(initial?.tags.join(", ") ?? "");
  const [owners, setOwners] = useState<string[]>(initial?.owners.map((o) => o.id) ?? []);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    setBusy(true);
    try {
      await onSubmit({
        name,
        slug,
        type,
        environment,
        description,
        git_repo_url: gitRepoUrl,
        tags: parseTags(tags),
        owner_ids: owners,
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : tr("common.opslaan_mislukt"));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={submit} className="space-y-4">
      {error && <Alert>{error}</Alert>}
      {gitManaged && <Alert kind="info">{tr("c.inventory.clusterform.dit_cluster_komt_uit_git")}</Alert>}
      <fieldset disabled={gitManaged} className="space-y-4 disabled:opacity-60">
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={tr("common.naam")} htmlFor="c-name">
            <Input
              id="c-name"
              required
              maxLength={128}
              value={name}
              onChange={(e) => {
                setName(e.target.value);
                if (!slugTouched) setSlug(slugify(e.target.value));
              }}
            />
          </Field>
          <Field label={tr("c.inventory.clusterform.slug")} htmlFor="c-slug" hint={tr("c.inventory.clusterform.korte_naam_voor_url_s")}>
            <Input
              id="c-slug"
              required
              pattern="[a-z0-9][a-z0-9\-]{0,62}"
              value={slug}
              onChange={(e) => {
                setSlug(e.target.value);
                setSlugTouched(true);
              }}
            />
          </Field>
          <Field label={tr("common.type")} htmlFor="c-type">
            <Select id="c-type" value={type} onChange={(e) => setType(e.target.value as ClusterType)}>
              {clusterTypes.map((t) => (
                <option key={t.value} value={t.value}>
                  {t.label}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={tr("common.omgeving")} htmlFor="c-env">
            <Select id="c-env" value={environment} onChange={(e) => setEnvironment(e.target.value as Environment)}>
              {environments.map((t) => (
                <option key={t.value} value={t.value}>
                  {t.label}
                </option>
              ))}
            </Select>
          </Field>
        </div>
        <Field label={tr("common.beschrijving")} htmlFor="c-desc">
          <Textarea id="c-desc" rows={2} maxLength={2000} value={description} onChange={(e) => setDescription(e.target.value)} />
        </Field>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={tr("c.inventory.clusterform.git_repository")} htmlFor="c-git" hint={gitManaged ? tr("c.inventory.clusterform.de_link_naar_cluster_yaml") : tr("c.inventory.clusterform.optioneel_een_link_naar_de")}>
            <Input
              id="c-git"
              placeholder="git@github.com:org/repo.git"
              value={gitRepoUrl}
              onChange={(e) => setGitRepoUrl(e.target.value)}
            />
          </Field>
          <Field label={tr("common.tags")} htmlFor="c-tags" hint={tr("c.inventory.clusterform.gescheiden_door_komma_s_of")}>
            <Input id="c-tags" placeholder={tr("c.inventory.clusterform.web_dc1")} value={tags} onChange={(e) => setTags(e.target.value)} />
          </Field>
        </div>
      </fieldset>
      <fieldset>
        <legend className="mb-1 text-sm font-medium text-slate-700 dark:text-slate-300">{tr("c.inventory.clusterform.owners")}</legend>
        <div className="flex flex-wrap gap-x-4 gap-y-2">
          {users.data?.map((u) => (
            <label key={u.id} className="flex items-center gap-2 text-sm">
              <input
                type="checkbox"
                className="size-4 rounded border-slate-300 accent-brand-600"
                checked={owners.includes(u.id)}
                onChange={(e) => setOwners(e.target.checked ? [...owners, u.id] : owners.filter((x) => x !== u.id))}
              />
              {u.username}
            </label>
          ))}
        </div>
      </fieldset>
      <div className="flex gap-2">
        <Button type="submit" disabled={busy}>
          {busy ? tr("common.opslaan_2") : submitLabel}
        </Button>
        {onCancel && (
          <Button type="button" variant="secondary" onClick={onCancel}>
            {tr("common.annuleren")}</Button>
        )}
      </div>
    </form>
  );
}
