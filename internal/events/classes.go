package events

// Class zegt wat een regel in de tijdlijn van What Broke betekent: een
// verandering die oorzaak kan zijn, een symptoom van een storing, of alleen
// informatie.
type Class string

const (
	ClassChange  Class = "change"
	ClassSymptom Class = "symptom"
	ClassInfo    Class = "info"
)

// classes geeft elke action in de catalogus een klasse. Een test faalt als
// er een ontbreekt. Voor een paar actions hangt het af van de payload; zie
// ClassOf.
var classes = map[string]Class{
	"auth.login": ClassInfo, "auth.login_new_ip": ClassInfo, "auth.known_ips_cleared": ClassInfo, "auth.login_failed": ClassInfo, "auth.logout": ClassInfo, "auth.session_ended": ClassInfo,
	"auth.password_changed": ClassInfo, "auth.totp_enabled": ClassInfo, "auth.totp_disabled": ClassInfo, "security.prod_2fa_changed": ClassInfo,
	"auth.reauth_failed": ClassInfo, "auth.totp_setup_started": ClassInfo, "auth.rate_limited": ClassInfo, "auth.login_blocked": ClassInfo, "auth.login_unblocked": ClassChange,
	"attention.snoozed": ClassInfo, "attention.reminded": ClassInfo, "attention.unsnoozed": ClassInfo,
	"security.import_token_created": ClassInfo, "security.import_token_rotated": ClassInfo, "security.import_token_updated": ClassInfo, "security.import_token_new_ip": ClassInfo, "security.import_token_known_ips_cleared": ClassInfo, "security.import_token_revoked": ClassInfo,
	"security.oidc_changed": ClassInfo, "auth.reauth": ClassInfo, "user.oidc_linked": ClassInfo, "user.oidc_unlinked": ClassInfo,
	"auth.break_glass_login": ClassInfo, "user.break_glass_changed": ClassInfo, "user.note_changed": ClassInfo,
	"user.created": ClassInfo, "user.disabled": ClassInfo, "user.enabled": ClassInfo, "user.role_changed": ClassInfo,
	"user.totp_reset": ClassInfo, "user.reset": ClassInfo, "auth.recovery_requested": ClassInfo, "user.sessions_revoked": ClassInfo, "audit.exported": ClassInfo, "audit.archived": ClassInfo, "audit.archive_changed": ClassChange, "jobs.cleaned": ClassInfo, "jobs.retention_changed": ClassChange, "history.cleaned": ClassInfo, "history.retention_changed": ClassChange,
	"audit.throttled": ClassInfo,

	"cluster.created": ClassInfo, "cluster.updated": ClassChange, "cluster.deleted": ClassInfo,
	"cluster.deployed": ClassChange, "cluster.spec_changed": ClassChange, "cluster.apply_snapshot_set": ClassChange, "cluster.release_tag_moved": ClassChange, "cluster.apply_snapshot_failed": ClassInfo, "secret.created": ClassChange,
	"cluster.database_added": ClassInfo, "cluster.database_applied": ClassChange, "cluster.database_removed": ClassInfo,
	"cluster.database_recovering": ClassChange, "cluster.database_recovered": ClassChange, "cluster.database_auto_recover": ClassChange,
	"cluster.database_resynced": ClassChange, "cluster.database_switchover": ClassChange, "cluster.database_reinitialized": ClassChange,
	"cluster.database_settings": ClassChange, "cluster.database_updated": ClassChange, "cluster.database_node_added": ClassChange,
	"cluster.database_down": ClassSymptom, "cluster.database_up": ClassInfo, "cluster.database_node_out": ClassSymptom,
	"cluster.database_node_back": ClassInfo, "cluster.database_restarted": ClassChange, "cluster.database_failover": ClassSymptom,
	"cluster.database_state_transfer": ClassInfo,
	"cluster.database_stuck":          ClassSymptom, "cluster.database_stuck_killed": ClassChange, "cluster.database_stuck_restarted": ClassChange,
	"cluster.database_conns_freed": ClassChange, "cluster.database_conns_role_timeout": ClassChange,
	"cluster.database_conns_alarm": ClassSymptom, "cluster.database_conns_resolved": ClassInfo,
	"cluster.database_orphan_alarm": ClassSymptom, "cluster.database_orphan_stopped": ClassChange,
	"cluster.database_replica_alarm": ClassSymptom, "cluster.database_replica_resolved": ClassInfo, "cluster.database_replica_reinit": ClassChange,
	"cluster.database_replica_healed": ClassChange, "cluster.database_replica_reinit_failed": ClassSymptom,
	"cluster.database_stuck_alarm": ClassSymptom, "cluster.database_stuck_resolved": ClassInfo, "cluster.database_auto_upgrade_off": ClassChange,
	"cluster.database_start_failed": ClassSymptom, "cluster.database_start_fixed": ClassChange, "cluster.database_start_alarm": ClassSymptom,
	"cluster.database_start_resolved": ClassInfo, "cluster.database_root_dropin": ClassChange,
	"zfs.arc_prune_alarm": ClassSymptom, "zfs.arc_prune_resolved": ClassInfo, "zfs.dnode_limit_applied": ClassChange,
	"zfs.dnode_limit_set": ClassChange, "zfs.dnode_limit_failed": ClassInfo,
	"zfs.action_done": ClassChange, "zfs.action_failed": ClassInfo,
	"security.tool_timeout": ClassSymptom, "security.baseline_changed": ClassChange, "security.baseline_applied": ClassChange,
	"security.baseline_ssh_kept": ClassChange, "security.baseline_ssh_rolled_back": ClassSymptom, "security.tool_off": ClassChange, "security.tool_on": ClassChange, "security.tool_stop": ClassChange,
	"node.service_crashloop": ClassSymptom, "node.service_crashloop_over": ClassInfo,
	"node.service_failed_long": ClassSymptom, "node.service_failed_recovered": ClassInfo,
	"node.ufw_repaired": ClassChange, "node.ufw_repair_failed": ClassSymptom,
	"cluster.database_upgrade_ran": ClassChange, "cluster.database_upgrade_failed": ClassSymptom, "cluster.db_selfheal_changed": ClassChange,
	"cluster.database_created": ClassChange, "cluster.database_dropped": ClassChange, "cluster.database_password": ClassChange,
	"cluster.database_user_dropped": ClassChange, "cluster.database_query": ClassChange, "cluster.database_trial_ok": ClassInfo, "cluster.database_trial_failed": ClassInfo,
	"cluster.database_not_added": ClassInfo, "cluster.sync_not_added": ClassInfo, "cluster.database_retired": ClassChange,
	"cluster.recipe_database": ClassChange, "cluster.recipe_database_failed": ClassSymptom,
	"recipe.saved": ClassInfo, "recipe.deleted": ClassInfo, "blueprint.saved": ClassInfo,
	"command.saved": ClassInfo, "command.deleted": ClassInfo,
	"logs.view_saved": ClassInfo, "logs.view_deleted": ClassInfo,
	"stack.imported": ClassInfo, "stack.saved": ClassChange, "stack.released": ClassChange, "stack.action": ClassChange,
	"crowdsec.settings_changed": ClassChange, "crowdsec.node_managed": ClassChange, "crowdsec.node_unmanaged": ClassChange,
	"crowdsec.parser_silent": ClassSymptom, "crowdsec.parser_ok": ClassInfo,
	"crowdsec.node_configured": ClassChange, "crowdsec.applied": ClassChange, "crowdsec.apply_failed": ClassSymptom,
	"crowdsec.removed": ClassChange, "crowdsec.ban_added": ClassInfo, "crowdsec.ban_removed": ClassInfo, "crowdsec.ban_shared": ClassInfo,
	"firewall.settings_changed": ClassChange, "firewall.mode_changed": ClassChange, "firewall.applied": ClassChange,
	"firewall.apply_failed": ClassSymptom, "firewall.rolled_back": ClassSymptom, "firewall.disabled": ClassChange,
	"auto.stopped": ClassSymptom, "auto.resumed": ClassChange,
	"disk.wear_high": ClassSymptom, "disk.smart_failed": ClassSymptom,
	"game_mode.started": ClassChange, "game_mode.ended": ClassChange, "game_mode.reminder": ClassSymptom,
	// A change freeze changes nothing on a node by itself; what starts
	// again after it has its own lines.
	"change_freeze.planned": ClassInfo, "change_freeze.started": ClassInfo, "change_freeze.ended": ClassInfo,
	"change_freeze.withdrawn": ClassInfo, "change_freeze.finished": ClassInfo,
	// The disaster recovery plan is a plan: choosing how important an app
	// is changes nothing on a node.
	"drp.app_updated": ClassInfo, "drp.app_reset": ClassInfo, "drp.proposals_accepted": ClassInfo, "drp.storage_updated": ClassInfo,
	"drp.assumption_updated": ClassInfo, "drp.offsite_app_updated": ClassInfo, "drp.offsite_speed_updated": ClassInfo,
	"drp.offsite_others_updated": ClassInfo, "drp.offsite_copy_updated": ClassInfo, "drp.offsite_copy_removed": ClassInfo,
	"firewall.rule_added": ClassChange, "firewall.rule_removed": ClassChange,
	"security.scope_saved": ClassChange, "security.scope_deleted": ClassChange, "security.finding_accepted": ClassChange,
	"security.finding_reopened": ClassChange, "security.kev_found": ClassSymptom,
	"security.scan_saved": ClassChange, "security.scan_deleted": ClassChange, "security.scan_started": ClassChange,
	"security.scan_done": ClassChange, "security.scan_failed": ClassSymptom, "security.scanner_linked": ClassChange,
	"crowdsec.list_added": ClassChange, "crowdsec.list_updated": ClassChange, "crowdsec.list_deleted": ClassChange,
	"crowdsec.list_changed": ClassChange, "crowdsec.list_rolled_back": ClassChange, "crowdsec.list_fetched": ClassInfo,
	"crowdsec.auto_blocked": ClassInfo, "crowdsec.auto_rules_changed": ClassChange, "crowdsec.notify_changed": ClassChange,
	"notify.sent_now":               ClassInfo,
	"notify.settings_changed":       ClassChange,
	"notify.muted":                  ClassChange,
	"notify.unmuted":                ClassChange,
	"crowdsec.console_disconnected": ClassChange, "crowdsec.console_off_changed": ClassChange,
	"crowdsec.edge_changed": ClassChange, "crowdsec.edge_failed": ClassSymptom,
	"crowdsec.console_key_changed": ClassChange, "crowdsec.console_enrolled": ClassChange, "crowdsec.console_enroll_failed": ClassSymptom,
	"node.software_updated": ClassChange, "node.software_update_failed": ClassInfo, "node.command_ran": ClassChange,
	"disk.settings_updated": ClassChange, "resources.settings_updated": ClassChange, "resources.fix_started": ClassChange, "disk.cleaned": ClassChange,
	"plugin.enabled": ClassChange, "plugin.disabled": ClassChange,
	"settings.upkeep_policy": ClassChange, "node.upkeep_done": ClassChange, "node.upkeep_failed": ClassInfo,
	"settings.update_policy": ClassChange, "cluster.update_policy": ClassChange, "cluster.auto_update_skipped": ClassInfo,
	"updates.security_started": ClassChange, "updates.security_settings": ClassChange,
	"cluster.secret_revealed":      ClassInfo,
	"ntfy.token_revealed":          ClassInfo,
	"ntfy.password_revealed":       ClassInfo,
	"cluster.database_move_copied": ClassChange, "cluster.database_move_failed": ClassInfo, "cluster.database_moved": ClassChange,
	"cluster.database_move_cancelled": ClassChange, "cluster.database_locked": ClassChange, "cluster.database_unlocked": ClassChange,
	"cluster.heal_started": ClassChange, "cluster.heal_done": ClassChange, "cluster.heal_failed": ClassInfo,
	"cluster.heal_auto_changed": ClassChange, "cluster.heal_auto_paused": ClassInfo,
	"node.heal_started": ClassChange, "node.heal_done": ClassChange, "node.heal_failed": ClassInfo,
	"node.created": ClassInfo, "node.updated": ClassChange, "node.pentest_changed": ClassChange, "node.deleted": ClassInfo,
	"vip.created": ClassChange, "vip.updated": ClassChange, "vip.deleted": ClassChange,

	"node.lifecycle_changed": ClassChange,

	"job.queued": ClassChange, "job.succeeded": ClassChange, "job.failed": ClassChange, "job.canceled": ClassInfo,
	"job.cancel_requested": ClassInfo, "job.retried": ClassChange, "job.gates_skipped": ClassChange,

	"agent.enrolled": ClassChange, "agent.enroll_failed": ClassInfo, "agent.command": ClassChange,
	"node.agent_upgraded": ClassChange, "node.agent_upgrade_failed": ClassInfo, "node.agent_too_old": ClassInfo,
	"settings.agent_upgrade_auto": ClassChange, "cluster.agent_upgrade_auto": ClassChange,
	"settings.agent_upgrade_prod_auto": ClassChange, "settings.agent_upgrade_night_only": ClassChange, "agents.prod_upgrade_queued": ClassChange, "agents.prod_upgrade_stopped": ClassChange,
	"docker.action_requested": ClassChange, "docker.console_opened": ClassInfo,
	"cloudflare.settings_changed": ClassChange, "cloudflare.record_created": ClassChange, "cloudflare.record_proxied": ClassChange,
	"cloudflare.records_fixed": ClassChange, "cloudflare.min_tls_set": ClassChange, "cloudflare.ranges_changed": ClassInfo, "cloudflare.realip_applied": ClassChange,
	"zoneopt.settings_changed": ClassChange, "zoneopt.applied": ClassChange, "zoneopt.reverted": ClassChange, "zoneopt.verify_failed": ClassSymptom,
	"lookforge.source_approved": ClassChange, "lookforge.source_removed": ClassChange, "lookforge.fetched": ClassInfo, "lookforge.fetch_failed": ClassInfo,
	"about.release_available": ClassInfo, "about.settings_changed": ClassChange, "branding.changed": ClassChange,
	"crashreport.settings_changed": ClassChange, "crashreport.cleared": ClassChange, "crashreport.exported": ClassInfo, "locale.default_changed": ClassChange,
	"clusterforge.update_started": ClassInfo, "clusterforge.updated": ClassChange, "clusterforge.update_failed": ClassSymptom,
	"clusterforge.move_started": ClassInfo, "clusterforge.moved": ClassChange, "clusterforge.move_failed": ClassSymptom,
	"clusterforge.server_behind": ClassSymptom, "clusterforge.standby_not_ready": ClassSymptom, "clusterforge.standby_ready": ClassChange, "clusterforge.standby_fixed": ClassChange,
	"clusterforge.standby_image_aligned": ClassChange, "clusterforge.standby_image_failed": ClassSymptom,
	"settings.agent_endpoints": ClassChange, "node.agent_reconfigured": ClassChange, "node.agent_reconfigure_failed": ClassInfo,
	"agent.revoked": ClassChange, "enrollment_token.created": ClassInfo, "enrollment_token.deleted": ClassInfo,
	"api_token.created": ClassInfo, "api_token.rotated": ClassInfo, "api_token.updated": ClassInfo, "api_token.new_ip": ClassInfo, "api_token.known_ips_cleared": ClassInfo, "api_token.rate_limited": ClassInfo, "api_token.deleted": ClassInfo,
	"node.facts_changed": ClassInfo,
	"node.cron_added":    ClassChange, "node.cron_removed": ClassChange, "node.cron_changed": ClassChange,
	"node.cron_failed": ClassSymptom, "node.cron_recovered": ClassInfo, "node.cron_logging": ClassChange,
	"node.cron_disabled": ClassChange, "node.cron_enabled": ClassChange,
	"cron_job.created": ClassChange, "cron_job.updated": ClassChange, "cron_job.enabled": ClassChange, "cron_job.disabled": ClassChange,
	"cron_job.deleted": ClassChange, "cron_job.run_requested": ClassChange, "cron_job.run_failed": ClassSymptom, "cron_job.run_stopped": ClassChange,
	"cron_job.dry_run": ClassInfo,

	"proxmox.created": ClassInfo, "proxmox.updated": ClassInfo, "proxmox.deleted": ClassInfo,
	"proxmox.sync_requested": ClassInfo, "proxmox.sync_failed": ClassSymptom, "proxmox.sync_recovered": ClassInfo,
	"pvehost.action_requested":            ClassChange,
	"pvehost.snapshot_rollback_requested": ClassChange,
	"publish.settings_changed":            ClassChange,
	"publish.default_site":                ClassChange,
	"publish.requested":                   ClassChange,
	"publish.adopted":                     ClassInfo,
	"publish.released":                    ClassInfo,
	"publish.cssthema_saved":              ClassInfo,
	"publish.cssthema_failed":             ClassSymptom,
	"publish.cssthema_recovered":          ClassInfo,
	"dockernet.daemon_json_updated":       ClassChange,
	"dockernet.mode_changed":              ClassChange,
	"dockernet.apply_requested":           ClassChange,
	"publish.client_headers":              ClassChange,
	"dockernet.daemon_json_failed":        ClassSymptom,
	"dockernet.docker_restarted":          ClassChange,
	"dockernet.restart_failed":            ClassSymptom,
	"dockernet.mirror_set":                ClassChange,
	"dockernet.mirror_failed":             ClassSymptom,
	"dockernet.restart_requested":         ClassChange,
	"dockernet.network_removed":           ClassChange,
	"dockernet.network_stuck":             ClassSymptom,
	"dockernet.network_failed":            ClassSymptom,
	"dockernet.network_replaced":          ClassChange,
	"dockernet.conflict_alarm":            ClassSymptom,
	"modlab.secret_set":                   ClassChange, "modlab.secret_deleted": ClassChange,
	"lokale_ai.secret_set": ClassChange, "lokale_ai.secret_deleted": ClassChange,
	"seaweed.fsck_lost": ClassSymptom, "seaweed.fsck_lost_resolved": ClassInfo, "seaweed.fsck_partial": ClassSymptom, "seaweed.fsck_partial_resolved": ClassInfo,
	"seaweed.fsck_failed": ClassSymptom, "seaweed.fsck_clean": ClassInfo, "seaweed.fsck_requested": ClassInfo,
	"seaweed.mount_404_storm": ClassSymptom, "seaweed.mount_404_ok": ClassInfo, "seaweed.mount_restarted": ClassSymptom,
	"dockernet.conflict_resolved":     ClassInfo,
	"configfile.written":              ClassChange,
	"configbackup.settings_changed":   ClassChange,
	"meldcentrum.settings_changed":    ClassChange,
	"configbackup.node_changed":       ClassChange,
	"configbackup.taken":              ClassInfo,
	"configbackup.failed":             ClassInfo,
	"configbackup.pinned":             ClassInfo,
	"configbackup.downloaded":         ClassInfo,
	"configbackup.restored":           ClassChange,
	"configbackup.imported":           ClassInfo,
	"configbackup.opnsense_saved":     ClassChange,
	"configbackup.opnsense_deleted":   ClassInfo,
	"netreqs.applied":                 ClassChange,
	"netreqs.ignored":                 ClassInfo,
	"netreqs.settings_changed":        ClassChange,
	"netreqs.extra_changed":           ClassChange,
	"opnsense.advice_applied":         ClassChange,
	"opnsense.advice_ignored":         ClassInfo,
	"opnsense.auto_applied":           ClassChange,
	"opnsense.auto_updated":           ClassChange,
	"opnsense.backup_downloaded":      ClassInfo,
	"opnsense.carp_requested":         ClassChange,
	"opnsense.change_requested":       ClassChange,
	"opnsense.firmware_requested":     ClassChange,
	"opnsense.key_pasted":             ClassInfo,
	"opnsense.sync_requested":         ClassChange,
	"publish.auto_cleanup":            ClassChange,
	"publish.auto_retry":              ClassInfo,
	"publish.auto_rule":               ClassChange,
	"publish.auto_started":            ClassChange,
	"publish.disabled":                ClassChange,
	"publish.host_css":                ClassChange,
	"publish.owner_cleared":           ClassInfo,
	"publish.owner_set":               ClassInfo,
	"publish.policy_deleted":          ClassChange,
	"publish.policy_saved":            ClassChange,
	"publish.scanned":                 ClassInfo,
	"publish.theme_saved":             ClassChange,
	"replace.cleaned":                 ClassChange,
	"replace.cleanup_requested":       ClassChange,
	"replace.keep":                    ClassInfo,
	"replace.recorded":                ClassInfo,
	"replace.taken_over":              ClassChange,
	"replace.takeover_requested":      ClassChange,
	"zabbixagent.applied":             ClassChange,
	"home_app.override":               ClassInfo,
	"home_app.doubt":                  ClassInfo,
	"pbs.api_requested":               ClassChange,
	"truenas.call_requested":          ClassChange,
	"aiverslag.call_requested":        ClassChange,
	"aiverslag.ext_install_requested": ClassChange,
	"ai.settings_updated":             ClassChange, "ai.action_proposed": ClassInfo, "ai.action_executed": ClassChange,
	"ai.action_failed": ClassInfo, "ai.action_rejected": ClassInfo, "ai.scan_finished": ClassInfo,
	"ai.diagnose_finished": ClassInfo, "ai.action_blocked": ClassInfo, "ai.kill_switch_on": ClassChange, "ai.kill_switch_off": ClassChange,
	"ai.cve_finished": ClassInfo, "security.cve_critical": ClassSymptom, "security.pentest_imported": ClassInfo,
	"ollama_access.settings_updated": ClassChange,
	"pbs.token_created":              ClassChange,
	"pbs.linked":                     ClassChange,
	"monitor.template_saved":         ClassChange, "monitor.template_deleted": ClassChange, "monitor.item_saved": ClassChange,
	"monitor.item_deleted": ClassChange, "monitor.trigger_saved": ClassChange, "monitor.trigger_deleted": ClassChange,
	"monitor.link_saved": ClassChange, "monitor.link_deleted": ClassChange, "monitor.host_saved": ClassChange,
	"monitor.script_saved": ClassChange, "monitor.script_approved": ClassChange, "monitor.script_deleted": ClassChange,
	"monitor.agent_key_created": ClassChange,
	"monitor.subnet_rule_saved": ClassChange, "monitor.subnet_rule_deleted": ClassChange, "monitor.subnet_host_added": ClassChange, "monitor.subnet_host_switched": ClassChange, "monitor.site_check_added": ClassChange, "monitor.site_check_switched": ClassChange, "monitor.problem_map_saved": ClassChange, "monitor.watch_saved": ClassChange, "monitor.watch_tested": ClassInfo, "monitor.problem_map_deleted": ClassChange, "monitor.agent_key_deleted": ClassChange,
	"monitor.host_deleted": ClassChange, "monitor.proxy_deleted": ClassChange, "monitor.proxy_key_enrolled": ClassChange, "monitor.proxy_key_pending": ClassSymptom, "monitor.proxy_key_approved": ClassChange, "monitor.proxy_key_revoked": ClassChange, "monitor.proxy_security_saved": ClassChange, "monitor.ssh_host_key_changed": ClassSymptom, "monitor.ssh_host_key_trusted": ClassChange, "monitor.sender_cert_issued": ClassChange, "monitor.sender_cert_revoked": ClassChange, "monitor.sender_tls_saved": ClassChange, "monitor.proxy_lost": ClassSymptom,
	"monitor.proxy_back": ClassInfo, "monitor.problem_opened": ClassSymptom, "monitor.problem_resolved": ClassInfo,
	"monitor.problem_acked": ClassChange, "monitor.problem_snoozed": ClassChange, "monitor.problem_grouped": ClassSymptom, "monitor.group_resolved": ClassInfo,
	"monitor.mute_saved": ClassChange, "monitor.mute_deleted": ClassChange, "monitor.settings_saved": ClassChange,
	"monitor.noise_report": ClassInfo, "monitor.template_imported": ClassChange,
	"monitor.drill_saved": ClassChange, "monitor.drill_started": ClassInfo, "monitor.drill_ended": ClassInfo,
	"monitor.netdevice_saved": ClassChange, "monitor.netdevice_deleted": ClassChange, "monitor.netdevices_accepted": ClassChange,
	"monitor.netdisc_settings": ClassChange, "monitor.logrule_saved": ClassChange, "monitor.logrule_deleted": ClassChange,
	"monitor.remedy_saved": ClassChange, "monitor.remedy_deleted": ClassChange, "monitor.remedy_resumed": ClassChange,
	"monitor.discovery_saved": ClassChange, "monitor.discovery_deleted": ClassChange,
	"monitor.zabbix_migrated": ClassChange, "monitor.hosts_switched": ClassChange, "monitor.service_saved": ClassChange, "monitor.service_deleted": ClassChange, "monitor.access_saved": ClassChange, "monitor.map_saved": ClassChange, "monitor.inventory_saved": ClassChange, "monitor.report": ClassInfo, "monitor.report_saved": ClassChange, "monitor.report_deleted": ClassChange, "monitor.map_deleted": ClassChange, "monitor.dashboard_saved": ClassChange, "monitor.dashboard_deleted": ClassChange, "monitor.alert_test": ClassInfo, "monitor.bi_export_saved": ClassChange, "monitor.bi_export_deleted": ClassChange, "monitor.maintenance_saved": ClassChange, "monitor.maintenance_deleted": ClassChange, "monitor.action_saved": ClassChange, "monitor.action_deleted": ClassChange, "monitor.problem_escalated": ClassSymptom,
	"monitor.remedy_ran": ClassChange, "monitor.remedy_skipped": ClassInfo,
	"zabbixpacks.saved": ClassChange, "zabbixpacks.deleted": ClassChange, "zabbixpacks.apply_requested": ClassChange,
	"zabbixpacks.imported": ClassChange, "zabbixpacks.import_failed": ClassInfo, "zabbixpacks.applied": ClassChange,
	"zabbixpacks.removed": ClassChange, "zabbixpacks.apply_failed": ClassInfo, "zabbixpacks.cluster_host": ClassChange,
	"zabbixagent.settings_changed": ClassChange, "zabbixagent.node_managed": ClassChange, "zabbixagent.node_unmanaged": ClassChange,
	"zabbixagent.psk_rotated": ClassChange, "zabbixagent.apply_failed": ClassInfo, "zabbixagent.proxy_assigned": ClassChange,
	"zabbixagent.remove_requested": ClassChange, "zabbixagent.removed": ClassChange, "zabbixagent.remove_failed": ClassInfo,
	"zabbix.host_linked": ClassInfo, "zabbix.host_unlinked": ClassInfo,
	"zabbix.dashboard_created": ClassInfo, "zabbix.dashboard_updated": ClassInfo, "zabbix.dashboard_deleted": ClassInfo,
	"zabbix.problem_started": ClassSymptom, "zabbix.problem_resolved": ClassInfo,
	"zabbix.problem_acknowledged": ClassInfo, "zabbix.problem_escalated": ClassInfo,
	"zabbix.maintenance_started": ClassChange, "zabbix.maintenance_ended": ClassChange, "zabbix.settings_changed": ClassChange,
	"proxmox.host_offline": ClassChange, "proxmox.host_online": ClassInfo,
	"proxmox.self_location_set": ClassInfo, "proxmox.self_location_cleared": ClassInfo,
	"node.link_proposed": ClassInfo, "node.link_confirmed": ClassChange, "node.link_ignored": ClassInfo,
	"vm.status_changed": ClassChange, "vm.moved": ClassChange, "vm.missing": ClassChange,

	"backup.fresh": ClassInfo, "backup.stale": ClassInfo, "backup.missing": ClassInfo,
	"backup.inventory_failed": ClassInfo, "backup.inventory_recovered": ClassInfo, "backup.policy_updated": ClassInfo,
	"backup.watch_updated": ClassInfo, "backup.sandbox_created": ClassInfo, "backup.sandbox_destroyed": ClassInfo,
	"backup.sandbox_destroy_failed": ClassInfo, "backup.sandbox_connection_refused": ClassInfo,
	"backup.verify_finished": ClassInfo, "backup.db_dumped": ClassInfo, "backup.db_dump_suspect": ClassInfo,
	"backup.db_dump_failed": ClassInfo, "backup.db_restored": ClassChange, "backup.db_restore_failed": ClassInfo,
	"backup.restore_test_ok": ClassInfo, "backup.restore_test_failed": ClassInfo,
	"backup.db_settings": ClassInfo,

	"drift.detected": ClassChange, "drift.changed": ClassChange, "drift.resolved": ClassInfo,
	"drift.check_failed": ClassInfo, "drift.ignore_added": ClassInfo, "drift.ignore_removed": ClassInfo,
	"drift.baseline_set": ClassInfo, "drift.remediation_requested": ClassChange,
	"drift.script_repair_requested": ClassChange, "node.proxmox_unlinked": ClassChange,

	"failover_test.created": ClassInfo, "failover_test.updated": ClassInfo, "failover_test.deleted": ClassInfo,
	"failover.fault_injected": ClassChange, "failover.fault_cleared": ClassChange, "failover.finished": ClassInfo,
	"disaster_scenario.created": ClassInfo, "disaster_scenario.updated": ClassInfo, "disaster_scenario.deleted": ClassInfo,
	"disaster.started": ClassInfo, "disaster.fault_injected": ClassChange, "disaster.fault_cleared": ClassChange,
	"disaster.finished": ClassInfo,
	"dr.started":        ClassInfo, "dr.aborted": ClassInfo, "dr.finished": ClassInfo, "cluster.recovery_targets_updated": ClassInfo,

	"service.created": ClassInfo, "service.updated": ClassInfo, "service.deleted": ClassInfo,
	"dependency.created": ClassInfo, "dependency.updated": ClassInfo, "dependency.deleted": ClassInfo,
	"service.status_changed": ClassSymptom,

	"gitops.repo_connected": ClassInfo, "gitops.repo_updated": ClassInfo, "gitops.repo_disconnected": ClassInfo,
	"gitops.commit_seen": ClassInfo, "gitops.sync_failed": ClassInfo, "gitops.sync_recovered": ClassInfo,
	"gitops.file_invalid": ClassInfo, "gitops.file_missing": ClassInfo, "gitops.change_planned": ClassInfo,
	"gitops.change_superseded": ClassInfo, "gitops.change_approved": ClassInfo, "gitops.change_rejected": ClassInfo,
	"gitops.change_applied": ClassChange, "gitops.change_failed": ClassChange, "gitops.reapply_requested": ClassChange,
	"cluster.git_linked": ClassInfo, "cluster.git_unlinked": ClassInfo,

	"node.status_changed": ClassSymptom, "cluster.status_changed": ClassSymptom, "vip.owner_changed": ClassSymptom, "vip.flapping": ClassSymptom,
	"ntfy.auth_synced": ClassChange, "ntfy.auth_drift": ClassSymptom, "ntfy.auth_ok": ClassInfo,
	"vipreach.garp_fixed": ClassChange, "vipreach.unreachable": ClassSymptom, "vipreach.reachable": ClassInfo, "vipreach.arping_installed": ClassChange,

	"incident.opened": ClassInfo, "incident.escalated": ClassInfo, "incident.resolved": ClassInfo,
	"incident.reopened": ClassInfo, "incident.note_updated": ClassInfo, "incident.analyzed": ClassInfo,

	"audit.syslog_updated":       ClassChange,
	"audit.syslog_test":          ClassInfo,
	"assistant.settings_updated": ClassInfo, "assistant.asked": ClassInfo, "assistant.budget_reached": ClassInfo,
	"risk.grade_changed": ClassInfo, "risk.accepted": ClassInfo, "risk.acceptance_removed": ClassInfo,
	"docs.target_connected": ClassInfo, "docs.target_updated": ClassInfo, "docs.target_disconnected": ClassInfo,
	"docs.published": ClassInfo, "docs.publish_failed": ClassInfo, "docs.publish_recovered": ClassInfo,
	"docs.summary_updated": ClassInfo, "docs.summary_removed": ClassInfo,

	"kube.scaled": ClassChange, "kube.restarted": ClassChange, "kube.rolled_back": ClassChange, "kube.deleted": ClassChange,
	"kube.cordoned": ClassChange, "kube.uncordoned": ClassChange, "kube.drained": ClassChange, "kube.applied": ClassChange,
	"kube.node_removed": ClassChange, "kube.rolled_out": ClassChange, "kube.app_status_changed": ClassSymptom,
	"kube.access_issued": ClassInfo, "kube.access_revoked": ClassInfo, "kube.snapshot_saved": ClassInfo,
	"kube.snapshot_restored": ClassChange, "kube.snapshot_restore_started": ClassChange,
}

// HasClass is true als de action een klasse heeft.
func HasClass(action string) bool {
	_, ok := classes[action]
	return ok
}

// ClassOf geeft de klasse van een event. Een statusovergang is alleen een
// symptoom als het erger wordt; terug naar gezond is informatie. Een VIP dat
// verhuist is informatie, een VIP zonder eigenaar een symptoom.
func ClassOf(action string, payload map[string]any) Class {
	c, ok := classes[action]
	if !ok {
		return ClassInfo
	}
	to, _ := payload["to"].(string)
	switch action {
	case "node.status_changed", "cluster.status_changed", "kube.app_status_changed":
		if !Bad(to) {
			return ClassInfo
		}
	case "service.status_changed":
		impact, _ := payload["impact"].(string)
		if !Bad(to) && (impact == "" || impact == "none") {
			return ClassInfo
		}
	case "vip.owner_changed":
		if payload["to"] != nil {
			return ClassInfo
		}
	}
	return c
}

// Bad is true voor een status die niet gezond is.
func Bad(status string) bool {
	return status == "degraded" || status == "down" || status == "split_brain"
}
