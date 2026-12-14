"use client";

import { Suspense } from "react";
import { ItemTiles, type ItemSpec } from "@/components/opnsense/ItemTable";
import { OpnGate } from "@/components/opnsense/bits";
import { PageHeader } from "@/components/ui";
import { tr } from "@/lib/tr";

export default function OpnSecurityPage() {
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.opnsense.beveiliging.gebruikers_certificaten_en_vpn")}
        description={tr("p.opnsense.beveiliging.gebruikers_en_groepen_van_de")}
      />
      <Suspense>
        <OpnGate>{(c) => <ItemTiles key={c.key} c={c} specs={specs} />}</OpnGate>
      </Suspense>
    </div>
  );
}

const specs: ItemSpec[] = [
  {
    title: tr("common.gebruikers"),
    search: "system/user/search",
    base: "system/user",
    x: "",
    root: "user",
    what: tr("p.opnsense.beveiliging.gebruiker"),
    name: "name",
    toggle: false,
    cols: [
      ["name", tr("common.naam")],
      ["descr", tr("p.opnsense.beveiliging.volledige_naam")],
      ["email", tr("p.opnsense.beveiliging.e_mail")],
      ["group_memberships", tr("p.opnsense.beveiliging.groepen")],
      ["disabled", tr("common.uit_2")],
    ],
    fields: () => [
      { key: "name", label: tr("p.opnsense.beveiliging.gebruikersnaam") },
      { key: "password", label: tr("common.wachtwoord"), hint: tr("p.opnsense.beveiliging.leeg_laten_om_het_te") },
      { key: "descr", label: tr("p.opnsense.beveiliging.volledige_naam") },
      { key: "email", label: tr("p.opnsense.beveiliging.e_mail") },
      { key: "group_memberships", label: tr("p.opnsense.beveiliging.groepen"), hint: tr("p.opnsense.beveiliging.met_komma_s_zoals_admins") },
      { key: "disabled", label: tr("p.opnsense.beveiliging.uitgeschakeld"), kind: "check" },
      { key: "authorizedkeys", label: tr("p.opnsense.beveiliging.ssh_sleutels"), kind: "textarea", wide: true },
    ],
    hint: tr("p.opnsense.beveiliging.root_en_clusterforge_beheer_je"),
  },
  {
    title: tr("p.opnsense.beveiliging.groepen"),
    search: "system/group/search",
    base: "system/group",
    x: "",
    root: "group",
    what: tr("p.opnsense.beveiliging.groep"),
    name: "name",
    toggle: false,
    cols: [
      ["name", tr("common.naam")],
      ["description", tr("common.omschrijving")],
      ["member", tr("p.opnsense.beveiliging.leden")],
    ],
    fields: () => [
      { key: "name", label: tr("common.naam") },
      { key: "description", label: tr("common.omschrijving") },
      { key: "member", label: tr("p.opnsense.beveiliging.leden"), hint: tr("p.opnsense.beveiliging.met_komma_s") },
      { key: "priv", label: tr("common.rechten"), hint: tr("p.opnsense.beveiliging.met_komma_s_zoals_page") },
    ],
  },
  {
    title: tr("common.certificaten"),
    search: "trust/cert/search",
    base: "trust/cert",
    x: "",
    root: "cert",
    what: tr("p.opnsense.beveiliging.certificaat"),
    name: "descr",
    toggle: false,
    cols: [
      ["descr", tr("common.naam")],
      ["commonname", tr("p.opnsense.beveiliging.common_name")],
      ["caref", tr("common.uitgever")],
      ["valid_to", tr("common.geldig_tot")],
      ["in_use", tr("p.opnsense.beveiliging.in_gebruik")],
    ],
    fields: () => [
      { key: "action", label: tr("common.soort"), kind: "select", options: [["import", tr("common.importeren")], ["internal", tr("p.opnsense.beveiliging.zelf_maken_met_een_ca")]] },
      { key: "descr", label: tr("common.naam") },
      { key: "caref", label: tr("p.opnsense.beveiliging.ca_bij_zelf_maken"), hint: tr("p.opnsense.beveiliging.de_refid_van_de_ca") },
      { key: "commonname", label: tr("p.opnsense.beveiliging.common_name") },
      { key: "altnames_dns", label: tr("p.opnsense.beveiliging.andere_namen_dns"), hint: tr("p.opnsense.beveiliging.met_komma_s") },
      { key: "crt_payload", label: tr("p.opnsense.beveiliging.certificaat_pem_bij_importeren"), kind: "textarea", wide: true },
      { key: "prv_payload", label: tr("p.opnsense.beveiliging.privesleutel_pem_bij_importeren"), kind: "textarea", wide: true },
    ],
    defaults: { action: "import" },
    hint: tr("p.opnsense.beveiliging.een_certificaat_dat_de_webinterface"),
  },
  {
    title: tr("p.opnsense.beveiliging.certificaatautoriteiten"),
    search: "trust/ca/search",
    base: "trust/ca",
    x: "",
    root: "ca",
    what: tr("p.opnsense.beveiliging.certificaatautoriteit"),
    name: "descr",
    toggle: false,
    cols: [
      ["descr", tr("common.naam")],
      ["commonname", tr("p.opnsense.beveiliging.common_name")],
      ["valid_to", tr("common.geldig_tot")],
    ],
    fields: () => [
      { key: "action", label: tr("common.soort"), kind: "select", options: [["internal", tr("p.opnsense.beveiliging.zelf_maken")], ["existing", tr("common.importeren")]] },
      { key: "descr", label: tr("common.naam") },
      { key: "commonname", label: tr("p.opnsense.beveiliging.common_name") },
      { key: "lifetime", label: tr("p.opnsense.beveiliging.geldig_dagen") },
      { key: "crt_payload", label: tr("p.opnsense.beveiliging.certificaat_pem_bij_importeren"), kind: "textarea", wide: true },
      { key: "prv_payload", label: tr("p.opnsense.beveiliging.privesleutel_pem_bij_importeren"), kind: "textarea", wide: true },
    ],
    defaults: { action: "internal", lifetime: "3650" },
  },
  {
    title: tr("p.opnsense.beveiliging.ipsec_verbindingen"),
    search: "ipsec/connections/searchConnection",
    base: "ipsec/connections",
    x: tr("p.opnsense.beveiliging.connection"),
    root: "connection",
    what: tr("p.opnsense.beveiliging.ipsec_verbinding"),
    name: "description",
    cols: [
      ["description", tr("common.naam")],
      ["local_addrs", tr("p.opnsense.beveiliging.hier")],
      ["remote_addrs", tr("p.opnsense.beveiliging.andere_kant")],
      ["version", "IKE"],
    ],
    fields: () => [
      { key: "enabled", label: tr("common.aan"), kind: "check" },
      { key: "description", label: tr("common.naam") },
      { key: "version", label: tr("p.opnsense.beveiliging.ike_versie"), kind: "select", options: [["2", tr("p.opnsense.beveiliging.ikev2")], ["1", tr("p.opnsense.beveiliging.ikev1")], ["0", tr("p.opnsense.beveiliging.beide")]] },
      { key: "local_addrs", label: tr("p.opnsense.beveiliging.eigen_adres") },
      { key: "remote_addrs", label: tr("p.opnsense.beveiliging.adres_van_de_andere_kant") },
      { key: "proposals", label: tr("common.voorstellen"), hint: tr("p.opnsense.beveiliging.default_of_zoals_aes256_sha256") },
    ],
    defaults: { enabled: "1", version: "2", proposals: "default" },
    hint: tr("p.opnsense.beveiliging.eigen_en_andere_authenticatie_en"),
  },
  {
    title: tr("p.opnsense.beveiliging.ipsec_tunnels_children"),
    search: "ipsec/connections/searchChild",
    base: "ipsec/connections",
    x: tr("p.opnsense.beveiliging.child"),
    root: "child",
    what: tr("p.opnsense.beveiliging.ipsec_tunnel"),
    name: "description",
    cols: [
      ["description", tr("common.naam")],
      ["connection", tr("p.opnsense.beveiliging.verbinding")],
      ["local_ts", tr("p.opnsense.beveiliging.eigen_net")],
      ["remote_ts", tr("p.opnsense.beveiliging.net_aan_de_andere_kant")],
    ],
    fields: () => [
      { key: "enabled", label: tr("common.aan"), kind: "check" },
      { key: "connection", label: tr("p.opnsense.beveiliging.verbinding_uuid") },
      { key: "description", label: tr("common.naam") },
      { key: "local_ts", label: tr("p.opnsense.beveiliging.eigen_net"), hint: tr("p.opnsense.beveiliging.zoals_192_168_10_0") },
      { key: "remote_ts", label: tr("p.opnsense.beveiliging.net_aan_de_andere_kant") },
    ],
    defaults: { enabled: "1" },
  },
  {
    title: tr("p.opnsense.beveiliging.ipsec_sleutels"),
    search: "ipsec/pre_shared_keys/searchItem",
    base: "ipsec/pre_shared_keys",
    x: tr("common.item"),
    root: "preSharedKey",
    what: tr("p.opnsense.beveiliging.ipsec_sleutel"),
    name: "ident",
    toggle: false,
    cols: [
      ["ident", tr("p.opnsense.beveiliging.eigen_id")],
      ["remote_ident", tr("p.opnsense.beveiliging.id_andere_kant")],
      ["keyType", tr("common.soort")],
      ["description", tr("common.omschrijving")],
    ],
    fields: () => [
      { key: "ident", label: tr("p.opnsense.beveiliging.eigen_id") },
      { key: "remote_ident", label: tr("p.opnsense.beveiliging.id_andere_kant") },
      { key: "keyType", label: tr("common.soort"), kind: "select", options: [["PSK", tr("p.opnsense.beveiliging.gedeelde_sleutel")], ["EAP", "EAP"]] },
      { key: "Key", label: tr("p.opnsense.beveiliging.sleutel") },
      { key: "description", label: tr("common.omschrijving"), wide: true },
    ],
    defaults: { keyType: "PSK" },
  },
  {
    title: tr("p.opnsense.beveiliging.ids_ips_beleid"),
    search: "ids/settings/searchPolicy",
    base: "ids/settings",
    x: tr("p.opnsense.beveiliging.policy"),
    root: "policy",
    what: tr("p.opnsense.beveiliging.ids_beleid"),
    name: "description",
    cols: [
      ["description", tr("common.naam")],
      ["prio", tr("p.opnsense.beveiliging.prioriteit")],
      ["action", tr("p.opnsense.beveiliging.bij_treffer")],
      ["new_action", tr("common.wordt")],
    ],
    fields: () => [
      { key: "enabled", label: tr("common.aan"), kind: "check" },
      { key: "description", label: tr("common.naam") },
      { key: "prio", label: tr("p.opnsense.beveiliging.prioriteit") },
      { key: "action", label: tr("p.opnsense.beveiliging.bij_treffer_alert_drop"), hint: tr("p.opnsense.beveiliging.met_komma_s") },
      { key: "new_action", label: tr("common.wordt"), kind: "select", options: [["default", tr("common.standaard_2")], ["alert", tr("p.opnsense.beveiliging.melden")], ["drop", tr("p.opnsense.beveiliging.tegenhouden")], ["disable", tr("common.uitzetten")]] },
      { key: "rulesets", label: tr("p.opnsense.beveiliging.regelsets"), hint: tr("p.opnsense.beveiliging.met_komma_s") },
    ],
    defaults: { enabled: "1", new_action: "alert" },
    hint: tr("p.opnsense.beveiliging.drop_houdt_verkeer_tegen_als"),
  },
  {
    title: tr("p.opnsense.beveiliging.traffic_shaper_pipes"),
    search: "trafficshaper/settings/searchPipes",
    base: "trafficshaper/settings",
    x: tr("p.opnsense.beveiliging.pipe"),
    root: "pipe",
    what: "shaper-pipe",
    name: "description",
    cols: [
      ["description", tr("common.naam")],
      ["bandwidth", tr("p.opnsense.beveiliging.bandbreedte")],
      ["bandwidthMetric", tr("p.opnsense.beveiliging.eenheid")],
    ],
    fields: () => [
      { key: "enabled", label: tr("common.aan"), kind: "check" },
      { key: "description", label: tr("common.naam") },
      { key: "bandwidth", label: tr("p.opnsense.beveiliging.bandbreedte") },
      { key: "bandwidthMetric", label: tr("p.opnsense.beveiliging.eenheid"), kind: "select", options: [[tr("p.opnsense.beveiliging.mbit"), tr("p.opnsense.beveiliging.mbit_s")], [tr("p.opnsense.beveiliging.kbit"), tr("p.opnsense.beveiliging.kbit_s")], [tr("p.opnsense.beveiliging.gbit"), tr("p.opnsense.beveiliging.gbit_s")]] },
    ],
    defaults: { enabled: "1", bandwidthMetric: tr("p.opnsense.beveiliging.mbit") },
  },
];
