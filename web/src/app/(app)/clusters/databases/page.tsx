"use client";

import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { Suspense, useState, type ReactNode } from "react";
import { Modal } from "@/components/Modal";
import { ProdConfirm, prodConfirmed, useProdTotp } from "@/components/ProdConfirm";
import { DumpsCard } from "@/components/databases/Dumps";
import { CopyBlock } from "@/components/inventory/InstallAgent";
import { formatBytes, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Alert, Badge, Button, Card, Field, Input, PageHeader } from "@/components/ui";
import {
  connectionText,
  useClusterComponents,
  useComponentDatabases,
  useCreateDatabase,
  useDropDatabase,
  useDropUser,
  useSetUserPassword,
  type ClusterComponent,
  type ComponentDatabase,
  type ComponentDatabases,
  type ComponentDatabaseUser,
} from "@/lib/components";
import { useCluster, useIsAdmin, type ClusterDetail } from "@/lib/inventory";
import { tr } from "@/lib/tr";

export default function ComponentDatabasesPage() {
  return (
    <Suspense>
      <Inner />
    </Suspense>
  );
}

// engines zijn de onderdelen met databases en gebruikers.
const engines = ["mariadb", "postgresql"];

function Inner() {
  const params = useSearchParams();
  const id = params.get("id") ?? "";
  const componentId = params.get("component") ?? "";
  const cluster = useCluster(id);
  const comps = useClusterComponents(id);
  const isAdmin = useIsAdmin();
  if (id === "") return <Alert>{tr("common.geen_cluster_opgegeven")}</Alert>;
  // Het gekozen onderdeel; zonder keuze MariaDB, dan PostgreSQL.
  const dbs = (comps.data ?? [])
    .filter((x) => engines.includes(x.engine))
    .sort((a, b) => engines.indexOf(a.engine) - engines.indexOf(b.engine));
  const comp = dbs.find((x) => x.id === componentId) ?? dbs[0];
  return (
    <QueryState q={cluster}>
      <QueryState q={comps}>
        {cluster.data && comps.data && (
          <div className="space-y-6">
            <PageHeader
              title={tr("p.clusters.databases.databases_en_gebruikers")}
              description={
                <>
                  {tr("p.clusters.databases.in")}{" "}{comp ? comp.title : tr("p.clusters.databases.de_database")} {" "}{tr("p.clusters.databases.van")}{" "}
                  <Link href={`/clusters/detail?id=${id}`} className="underline">
                    {cluster.data.name}
                  </Link>
                  .{" "}
                  {comp?.engine === "postgresql"
                    ? tr("p.clusters.databases.clusterforge_schrijft_op_de_primary")
                    : tr("p.clusters.databases.galera_zet_een_nieuwe_database")}
                </>
              }
            />
            {dbs.length > 1 && comp && (
              <nav className="flex flex-wrap gap-2" aria-label={tr("common.database")}>
                {dbs.map((x) => (
                  <Link key={x.id} href={`/clusters/databases?id=${id}&component=${x.id}`}>
                    <Button
                      variant={x.id === comp.id ? "primary" : "secondary"}
                      aria-current={x.id === comp.id ? "page" : undefined}
                    >
                      {x.title}
                    </Button>
                  </Link>
                ))}
              </nav>
            )}
            {!comp ? (
              <Alert>{tr("p.clusters.databases.dit_cluster_heeft_geen_database")}</Alert>
            ) : comp.applied_revision === null ? (
              <Alert>{tr("p.clusters.databases.deze_database_is_nog_nooit")}</Alert>
            ) : (
              <div key={comp.id} className="space-y-6">
                <Lists c={cluster.data} comp={comp} isAdmin={isAdmin} />
                <DumpsCard clusterId={id} comp={comp} isAdmin={isAdmin} />
              </div>
            )}
          </div>
        )}
      </QueryState>
    </QueryState>
  );
}

type Dialog =
  | { kind: "create" }
  | { kind: "drop-db"; db: ComponentDatabase }
  | { kind: "password"; user: ComponentDatabaseUser }
  | { kind: "drop-user"; user: ComponentDatabaseUser };

// systemLabel zegt van wie een gebruiker is die ClusterForge niet beheert.
function systemLabel(d: ComponentDatabases, u: ComponentDatabaseUser) {
  if (d.engine !== "postgresql") return tr("p.clusters.databases.van_mariadb");
  return u.name.startsWith("cf_herstel_") ? tr("p.clusters.databases.tijdelijk_om_terug_te_zetten") : tr("p.clusters.databases.van_postgresql");
}

function Lists({ c, comp, isAdmin }: { c: ClusterDetail; comp: ClusterComponent; isAdmin: boolean }) {
  const q = useComponentDatabases(c.id, comp.id);
  const [dialog, setDialog] = useState<Dialog | null>(null);
  const d = q.data;
  const pg = d?.engine === "postgresql";
  return (
    <QueryState q={q}>
      {d && (
        <div className="space-y-6">
          <p className="text-sm text-slate-600 dark:text-slate-400">
            {tr("p.clusters.databases.een_app_verbindt_met")}{" "}
            <code>
              {d.address}:{d.port}
            </code>
            {tr("p.clusters.databases.clusterforge_las_dit_op", { node: d.node })}{pg && tr("p.clusters.databases.de_primary")}{tr("p.clusters.databases.de_verbindingen_zijn_die_op", { node: d.node })}</p>
          <Card
            title={
              <span className="flex flex-wrap items-start justify-between gap-2">
                <span>{tr("common.databases")}</span>
                {isAdmin && <Button onClick={() => setDialog({ kind: "create" })}>{tr("p.clusters.databases.database_aanmaken")}</Button>}
              </span>
            }
          >
            {d.databases.length === 0 ? (
              <p className="text-sm text-slate-600 dark:text-slate-400">
                {tr("p.clusters.databases.er_staat_nog_geen_database")}</p>
            ) : (
              <div className="overflow-x-auto">
                <table className={tableClass}>
                  <thead>
                    <tr>
                      <th className={thClass}>{tr("common.database")}</th>
                      <th className={thClass}>{tr("common.grootte")}</th>
                      <th className={thClass}>{tr("common.tabellen")}</th>
                      <th className={thClass}>{tr("common.verbindingen")}</th>
                      <th className={thClass}>{tr("p.clusters.databases.gebruikers")}</th>
                      {isAdmin && <th className={thClass} />}
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                    {d.databases.map((db) => (
                      <tr key={db.name}>
                        <td className={tdClass + " font-medium"}>{db.name}</td>
                        <td className={tdClass}>{formatBytes(db.size_bytes)}</td>
                        <td className={tdClass}>{db.tables >= 0 ? db.tables : "?"}</td>
                        <td className={tdClass}>{db.connections}</td>
                        <td className={tdClass}>
                          {db.users.length > 0 ? db.users.join(", ") : <span className="text-slate-500">{tr("common.geen_2")}</span>}
                        </td>
                        {isAdmin && (
                          <td className={tdClass + " text-right"}>
                            <Button variant="ghost" className="text-red-700 dark:text-red-400" onClick={() => setDialog({ kind: "drop-db", db })}>
                              {tr("common.weghalen")}</Button>
                          </td>
                        )}
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </Card>
          <Card title={tr("p.clusters.databases.gebruikers")}>
            <div className="overflow-x-auto">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("common.gebruiker")}</th>
                    <th className={thClass}>{tr("p.clusters.databases.mag_inloggen_vanaf")}</th>
                    <th className={thClass}>{tr("p.clusters.databases.rechten")}</th>
                    {isAdmin && <th className={thClass} />}
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {d.users.map((u) => (
                    <tr key={u.name}>
                      <td className={tdClass}>
                        <span className="font-medium">{u.name}</span>
                        {u.system && (
                          <span className="ml-2">
                            <Badge tone="slate">{systemLabel(d, u)}</Badge>
                          </span>
                        )}
                      </td>
                      <td className={tdClass}>
                        {pg ? <span className="text-slate-500">{tr("p.clusters.databases.de_nodes_en_het_vip")}</span> : u.hosts.join(", ")}
                      </td>
                      <td className={tdClass}>
                        <Rights u={u} pg={pg} />
                      </td>
                      {isAdmin && (
                        <td className={tdClass + " text-right whitespace-nowrap"}>
                          {!u.system && (
                            <>
                              <Button variant="ghost" onClick={() => setDialog({ kind: "password", user: u })}>
                                {tr("p.clusters.databases.nieuw_wachtwoord")}</Button>
                              <Button
                                variant="ghost"
                                className="text-red-700 dark:text-red-400"
                                onClick={() => setDialog({ kind: "drop-user", user: u })}
                              >
                                {tr("common.weghalen")}</Button>
                            </>
                          )}
                        </td>
                      )}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </Card>
        </div>
      )}
      {d && dialog?.kind === "create" && <CreateDialog c={c} comp={comp} d={d} onClose={() => setDialog(null)} />}
      {d && dialog?.kind === "drop-db" && (
        <DropDatabaseDialog c={c} comp={comp} pg={pg} db={dialog.db} onClose={() => setDialog(null)} />
      )}
      {dialog?.kind === "password" && (
        <PasswordDialog c={c} comp={comp} d={d} user={dialog.user} onClose={() => setDialog(null)} />
      )}
      {dialog?.kind === "drop-user" && (
        <DropUserDialog c={c} comp={comp} pg={pg} user={dialog.user} onClose={() => setDialog(null)} />
      )}
    </QueryState>
  );
}

function Rights({ u, pg }: { u: ComponentDatabaseUser; pg: boolean }) {
  if (u.global.length === 0 && u.databases.length === 0) return <span className="text-slate-500">{tr("common.geen_2")}</span>;
  return (
    <ul className="space-y-0.5">
      {u.global.length > 0 && (
        <li>
          {pg ? tr("p.clusters.databases.rol") : tr("p.clusters.databases.alle_databases")}: {u.global.length > 6 ? tr("p.clusters.databases.n_rechten", { count: u.global.length }) : u.global.join(", ")}
        </li>
      )}
      {u.databases.map((g) => (
        <li key={g.database}>
          {g.database}: {g.all ? (pg ? tr("p.clusters.databases.eigenaar_alle_rechten") : tr("p.clusters.databases.alle_rechten")) : g.privileges.join(", ")}
        </li>
      ))}
    </ul>
  );
}

// Secret toont een wachtwoord één keer, met wat de app nodig heeft.
function Secret({ text }: { text: string }) {
  return (
    <div className="space-y-2">
      <Alert kind="info">
        {tr("p.clusters.databases.bewaar_het_wachtwoord_nu_bijvoorbeeld")}</Alert>
      <CopyBlock text={text} />
    </div>
  );
}

function CreateDialog({
  c,
  comp,
  d,
  onClose,
}: {
  c: ClusterDetail;
  comp: ClusterComponent;
  d: ComponentDatabases;
  onClose: () => void;
}) {
  const create = useCreateDatabase(c.id, comp.id);
  const [name, setName] = useState("");
  const [user, setUser] = useState("");
  const done = create.data;
  return (
    <Modal title={tr("p.clusters.databases.database_aanmaken")} onClose={onClose}>
      {done ? (
        <div className="space-y-4 text-sm">
          <p>
            {tr("common.database")}{" "}<strong>{done.database}</strong> {" "}{tr("p.clusters.databases.staat_erin_met_gebruiker")}{" "}<strong>{done.user}</strong> {" "}{tr("p.clusters.databases.die_er_alle_rechten_op")}</p>
          <Secret text={connectionText(done)} />
          <div className="flex justify-end">
            <Button onClick={onClose}>{tr("common.klaar")}</Button>
          </div>
        </div>
      ) : (
        <form
          className="space-y-4 text-sm"
          onSubmit={(e) => {
            e.preventDefault();
            create.mutate({ name, user: user || undefined });
          }}
        >
          <Field label={tr("common.naam")} htmlFor="db-name" hint={tr("p.clusters.databases.kleine_letters_cijfers_en_zoals")}>
            <Input id="db-name" value={name} onChange={(e) => setName(e.target.value)} autoFocus />
          </Field>
          <Field label={tr("common.gebruiker")} htmlFor="db-user" hint={tr("p.clusters.databases.standaard_dezelfde_naam_als_de")}>
            <Input id="db-user" value={user} placeholder={name} onChange={(e) => setUser(e.target.value)} />
          </Field>
          {d.engine === "postgresql" ? (
            <p className="text-slate-600 dark:text-slate-400">
              {tr("p.clusters.databases.de_gebruiker_krijgt_een_sterk", { address: d.address })}</p>
          ) : (
            <p className="text-slate-600 dark:text-slate-400">
              {tr("p.clusters.databases.de_gebruiker_krijgt_een_sterk_2", { hosts: d.hosts.join(", ") })}</p>
          )}
          {create.isError && <Alert>{create.error.message}</Alert>}
          <div className="flex justify-end gap-2">
            <Button type="button" variant="secondary" onClick={onClose}>
              {tr("common.annuleren")}</Button>
            <Button type="submit" disabled={name === "" || create.isPending}>
              {create.isPending ? tr("common.bezig_3") : tr("p.clusters.databases.aanmaken")}
            </Button>
          </div>
        </form>
      )}
    </Modal>
  );
}

function PasswordDialog({
  c,
  comp,
  d,
  user,
  onClose,
}: {
  c: ClusterDetail;
  comp: ClusterComponent;
  d?: ComponentDatabases;
  user: ComponentDatabaseUser;
  onClose: () => void;
}) {
  const set = useSetUserPassword(c.id, comp.id);
  const totp = useProdTotp();
  const [confirm, setConfirm] = useState("");
  const prod = c.environment === "prod";
  const done = set.data;
  return (
    <Modal title={tr("p.clusters.databases.nieuw_wachtwoord_voor", { name: user.name })} onClose={onClose}>
      <div className="space-y-4 text-sm">
        {done ? (
          <>
            <Secret
              text={connectionText({
                address: d?.address ?? "",
                port: d?.port ?? 3306,
                database: user.databases.length === 1 ? user.databases[0].database : undefined,
                user: done.user,
                password: done.password,
              })}
            />
            <div className="flex justify-end">
              <Button onClick={onClose}>{tr("common.klaar")}</Button>
            </div>
          </>
        ) : (
          <>
            <p>
              {tr("p.clusters.databases.krijgt", { name: user.name })}{user.hosts.length > 0 && ` op ${user.hosts.join(", ")}`} {" "}{tr("p.clusters.databases.een_nieuw_wachtwoord_het_oude", { name: user.name })}</p>
            {prod && <ProdConfirm slug={c.slug} value={confirm} onChange={setConfirm} />}
            {set.isError && <Alert>{set.error.message}</Alert>}
            <div className="flex justify-end gap-2">
              <Button variant="secondary" onClick={onClose}>
                {tr("common.annuleren")}</Button>
              <Button
                disabled={set.isPending || (prod && !prodConfirmed(c.slug, confirm, totp))}
                onClick={() => set.mutate({ user: user.name, confirm: prod ? confirm : undefined })}
              >
                {set.isPending ? tr("common.bezig_3") : tr("p.clusters.databases.nieuw_wachtwoord")}
              </Button>
            </div>
          </>
        )}
      </div>
    </Modal>
  );
}

function DropDatabaseDialog({
  c,
  comp,
  pg,
  db,
  onClose,
}: {
  c: ClusterDetail;
  comp: ClusterComponent;
  pg: boolean;
  db: ComponentDatabase;
  onClose: () => void;
}) {
  const drop = useDropDatabase(c.id, comp.id);
  return (
    <DropDialog
      c={c}
      title={tr("p.clusters.databases.database_weghalen", { name: db.name })}
      name={db.name}
      pending={drop.isPending}
      error={drop.isError ? drop.error.message : ""}
      onClose={onClose}
      onDrop={(typed, confirm) => drop.mutate({ name: db.name, typed, confirm }, { onSuccess: onClose })}
    >
      <p>
        {db.name} ({formatBytes(db.size_bytes)}, {db.tables >= 0 ? tr("common.f.n_tabellen", { count: db.tables }) : tr("p.clusters.databases.tabellen_onbekend")}{tr("p.clusters.databases.gaat_weg_op_alle_nodes")}</p>
      {db.connections > 0 && (
        <Alert>
          {tr("p.clusters.databases.er")}{" "}{db.connections === 1 ? tr("p.clusters.databases.is_nu_1_verbinding") : tr("p.clusters.databases.zijn_nu_verbindingen", { connections: db.connections })} {" "}{tr("p.clusters.databases.met_een_app_gebruikt_haar", { name: db.name })}{pg && tr("p.clusters.databases.postgresql_weigert_weghalen_zolang_er")}
        </Alert>
      )}
      {db.users.length > 0 &&
        (pg ? (
          <p className="text-slate-600 dark:text-slate-400">
            {db.users.join(", ")} {db.users.length === 1 ? tr("p.clusters.databases.blijft") : tr("p.clusters.databases.blijven")} {" "}{tr("p.clusters.databases.bestaan_haal")}{" "}
            {db.users.length === 1 ? tr("p.clusters.databases.hem") : "ze"} {" "}{tr("p.clusters.databases.daarna_apart_weg_bij_gebruikers")}</p>
        ) : (
          <p className="text-slate-600 dark:text-slate-400">
            {db.users.join(", ")} {db.users.length === 1 ? tr("p.clusters.databases.houdt_zijn") : tr("p.clusters.databases.houden_hun")} {" "}{tr("p.clusters.databases.rechten_op_de_naam_haal", { name: db.name })}{" "}
            {db.users.length === 1 ? tr("p.clusters.databases.hem") : "ze"} {" "}{tr("p.clusters.databases.apart_weg_bij_gebruikers")}</p>
        ))}
    </DropDialog>
  );
}

function DropUserDialog({
  c,
  comp,
  pg,
  user,
  onClose,
}: {
  c: ClusterDetail;
  comp: ClusterComponent;
  pg: boolean;
  user: ComponentDatabaseUser;
  onClose: () => void;
}) {
  const drop = useDropUser(c.id, comp.id);
  return (
    <DropDialog
      c={c}
      title={tr("p.clusters.databases.gebruiker_weghalen", { name: user.name })}
      name={user.name}
      pending={drop.isPending}
      error={drop.isError ? drop.error.message : ""}
      onClose={onClose}
      onDrop={(typed, confirm) => drop.mutate({ user: user.name, typed, confirm }, { onSuccess: onClose })}
    >
      {pg ? (
        <p>
          {tr("p.clusters.databases.gaat_weg_met_al_zijn", { name: user.name })}</p>
      ) : (
        <p>
          {tr("p.clusters.databases.gaat_weg_op_met_al", { name: user.name, hosts: user.hosts.join(", ") })}</p>
      )}
    </DropDialog>
  );
}

function DropDialog({
  c,
  title,
  name,
  pending,
  error,
  onClose,
  onDrop,
  children,
}: {
  c: ClusterDetail;
  title: string;
  name: string;
  pending: boolean;
  error: string;
  onClose: () => void;
  onDrop: (typed: string, confirm?: string) => void;
  children: ReactNode;
}) {
  const totp = useProdTotp();
  const [typed, setTyped] = useState("");
  const [confirm, setConfirm] = useState("");
  const prod = c.environment === "prod";
  return (
    <Modal title={title} onClose={onClose}>
      <div className="space-y-4 text-sm">
        {children}
        <Field label={tr("p.clusters.databases.tik_om_te_bevestigen", { name })} htmlFor="drop-name">
          <Input id="drop-name" value={typed} onChange={(e) => setTyped(e.target.value)} autoComplete="off" />
        </Field>
        {prod && <ProdConfirm slug={c.slug} value={confirm} onChange={setConfirm} />}
        {error && <Alert>{error}</Alert>}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button
            variant="danger"
            disabled={typed !== name || pending || (prod && !prodConfirmed(c.slug, confirm, totp))}
            onClick={() => onDrop(typed, prod ? confirm : undefined)}
          >
            {pending ? tr("common.bezig_3") : tr("common.weghalen")}
          </Button>
        </div>
      </div>
    </Modal>
  );
}
