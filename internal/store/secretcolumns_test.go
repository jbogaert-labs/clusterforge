package store_test

import (
	"context"
	"regexp"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// secretColumn finds columns whose name suggests a secret.
var secretColumn = regexp.MustCompile(`(?i)(secret|token|passw|passphrase|private|credential|api_?key|psk|csrf|community|macros|snmp|_enc$|sealed|^params$|_key$|^key$|^pem$)`)

// knownColumns says for every such column how it is kept. A new column makes
// TestSecretColumns fail until it is here: seal a secret with the master key
// (internal/sealing, or secrets.Box with a key id column) or keep its hash.
var knownColumns = map[string]string{
	"ai_audit.token_name":                  "name, not the secret",
	"ai_settings.cloud_key_enc":            "sealed (secrets.Box)",
	"api_tokens.token_hash":                "hash",
	"assistant_settings.api_key_enc":       "sealed (secrets.Box)",
	"capacity_history.key":                 "not a secret",
	"cloudflare_settings.token_enc":        "sealed (secrets.Box)",
	"cloudflare_settings.token_key_id":     "id of the master key",
	"configbackup_opnsense.secret":         "sealed (secrets.Box)",
	"cron_sync_nodes.public_key":           "public key",
	"crowdsec_settings.console_key_enc":    "sealed (secrets.Box)",
	"crowdsec_settings.notify_enc":         "sealed (secrets.Box)",
	"db_dumps.no_primary_key":              "not a secret",
	"db_migrations.source_key":             "not a secret",
	"disaster_scenarios.params":            "no secrets",
	"disk_wear.disk_key":                   "not a secret",
	"disk_wear_history.disk_key":           "not a secret",
	"docker_stack_revisions.files_enc":     "sealed (secrets.Box)",
	"docker_stacks.files_enc":              "sealed (secrets.Box)",
	"docs_targets.token_enc":               "sealed (secrets.Box)",
	"drift_ignores.key":                    "not a secret",
	"drp_assumptions.key":                  "not a secret",
	"enrollment_tokens.token_hash":         "hash",
	"git_repos.token_enc":                  "sealed (secrets.Box)",
	"home_app_doubts.service_key":          "not a secret",
	"home_apps.key":                        "not a secret",
	"import_findings.token_name":           "name, not the secret",
	"jobs.params":                          "secrets in it are sealed by the package that makes the job",
	"kube_events.key":                      "not a secret",
	"login_guard.key":                      "not a secret",
	"lokaleai_secrets.value_enc":           "sealed (secrets.Box)",
	"lookforge_fetches.token_name":         "name, not the secret",
	"modlab_secrets.value_enc":             "sealed (secrets.Box)",
	"mon_discovery_rules.key":              "not a secret",
	"mon_groups.key":                       "not a secret",
	"mon_discovery_rules.master_key":       "not a secret",
	"mon_discovery_rules.params":           "sealed (cfbox1:)",
	"mon_hosts.macros":                     "sealed (cfbox1:)",
	"mon_item_values.key":                  "not a secret",
	"mon_items.key":                        "not a secret",
	"mon_items.master_key":                 "not a secret",
	"mon_items.params":                     "sealed (cfbox1:)",
	"mon_problems.source_key":              "not a secret",
	"mon_settings.key":                     "not a secret",
	"mon_subnet_found.snmp_descr":          "what the device answered",
	"mon_subnet_found.snmp_name":           "what the device answered",
	"mon_subnet_found.snmp_oid":            "what the device answered",
	"mon_subnet_rules.snmp":                "sealed (cfbox1:)",
	"mon_templates.macros":                 "sealed (cfbox1:)",
	"netreqs_status.firewall_key":          "not a secret",
	"node_crons.key":                       "not a secret",
	"notify_log.key":                       "not a secret",
	"notify_problems.key":                  "not a secret",
	"notify_settings.channels_enc":         "sealed (secrets.Box)",
	"oidc_settings.client_secret":          "sealed (secrets.Box)",
	"oidc_settings.client_secret_key":      "id of the master key",
	"opnsense_auto.cluster_key":            "not a secret",
	"plugin_seen.key":                      "not a secret",
	"plugins.key":                          "not a secret",
	"proxmox_connections.token_id":         "name, not the secret",
	"proxmox_connections.token_secret_enc": "sealed (secrets.Box)",
	"publish_auto_items.service_key":       "not a secret",
	"publish_auto_rules.service_key":       "not a secret",
	"publish_cssthema.api_key":             "sealed (secrets.Box)",
	"publish_cssthema.api_key_key":         "id of the master key",
	"publish_owners.service_key":           "not a secret",
	"publish_settings.authentik_token_enc": "sealed (secrets.Box)",
	"publish_settings.npm_secret_enc":      "sealed (secrets.Box)",
	"secrets.value_enc":                    "sealed (secrets.Box)",
	"security_findings.key":                "not a secret",
	"security_import_tokens.token_hash":    "hash",
	"security_update_runs.group_key":       "not a secret",
	"sessions.csrf_token":                  "hash",
	"users.password_hash":                  "hash",
	"users.totp_secret":                    "sealed (cfbox1:)",
	"zabbix_agent_nodes.psk_enc":           "sealed (secrets.Box)",
	"zabbix_agent_nodes.psk_hash":          "hash",
	"zabbix_agent_nodes.psk_identity":      "name, not the secret",
	"zabbix_agent_nodes.psk_key_id":        "id of the master key",
	"zabbix_agent_settings.api_token_enc":  "sealed (secrets.Box)",
	"zabbix_agent_settings.api_token_id":   "id of the master key",
	"zabbix_pack_hosts.pack_key":           "not a secret",
	"zabbix_pack_nodes.pack_key":           "not a secret",
	"zabbix_packs.key":                     "not a secret",
	"zoneopt_settings.token_enc":           "sealed (secrets.Box)",
	"zoneopt_settings.token_key_id":        "id of the master key",
}

// TestSecretColumns: nobody adds a column for a secret without saying how it
// is protected.
func TestSecretColumns(t *testing.T) {
	pool := storetest.DB(t)
	rows, err := pool.Query(context.Background(), `SELECT table_name || '.' || column_name, column_name FROM information_schema.columns
		WHERE table_schema = 'public' AND data_type IN ('text', 'bytea', 'jsonb', 'json', 'character varying', 'ARRAY') ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	var full, name string
	if _, err := pgx.ForEachRow(rows, []any{&full, &name}, func() error {
		seen[full] = true
		if secretColumn.MatchString(name) && knownColumns[full] == "" {
			t.Errorf("%s: say in knownColumns how this column is protected", full)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for c := range knownColumns {
		if !seen[c] {
			t.Errorf("%s no longer exists; remove it from knownColumns", c)
		}
	}
}
