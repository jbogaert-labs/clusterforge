-- +goose Up
-- Site profile: the templates and the AI settings had the addresses of one
-- particular network as defaults (the LDAP clients, the admin VLAN, Ollama
-- on the AI machine, ntfy, the home-automation network). Those defaults are
-- now empty or neutral (ollama.home.arpa). An existing cluster that never
-- set such a parameter itself used the old default: it is pinned in its spec
-- here, so nothing changes after the update. A value already set stays.

UPDATE clusters SET spec = jsonb_set(spec, '{params,ldap_allow}', to_jsonb('192.168.10.0/24'::text), true)
WHERE template_name = 'authentik' AND jsonb_typeof(spec -> 'params') = 'object'
    AND coalesce(spec -> 'params' ->> 'ldap_allow', '') = '';

UPDATE clusters SET spec = jsonb_set(spec, '{params,admin_allow}', to_jsonb('192.168.90.0/24 192.168.113.0/24 192.168.115.0/24'::text), true)
WHERE template_name = 'nginx-proxy-manager' AND jsonb_typeof(spec -> 'params') = 'object'
    AND coalesce(spec -> 'params' ->> 'admin_allow', '') = '';

UPDATE clusters SET spec = jsonb_set(spec, '{params,ntfy_url}', to_jsonb('http://192.168.109.10'::text), true)
WHERE template_name = 'cssthema' AND jsonb_typeof(spec -> 'params') = 'object'
    AND coalesce(spec -> 'params' ->> 'ntfy_url', '') = '';

UPDATE clusters SET spec = jsonb_set(spec, '{params,ollama_url}', to_jsonb('http://192.168.10.151:11434'::text), true)
WHERE template_name IN ('media-platform', 'modlab') AND jsonb_typeof(spec -> 'params') = 'object'
    AND coalesce(spec -> 'params' ->> 'ollama_url', '') = '';

-- Home Assistant always had a rule to 192.168.30.0/24 (home automation);
-- that is now the new parameter domotica_net.
UPDATE clusters SET spec = jsonb_set(spec, '{params,domotica_net}', to_jsonb('192.168.30.0/24'::text), true)
WHERE template_name = 'home-assistant' AND jsonb_typeof(spec -> 'params') = 'object'
    AND coalesce(spec -> 'params' ->> 'domotica_net', '') = '';

-- The ai plugin without saved settings used the old Ollama default: it
-- becomes a saved setting.
INSERT INTO ai_settings (id, ollama_url, model, num_ctx, windows, request_timeout_s, max_wait_min)
SELECT true, 'http://192.168.10.151:11434', 'qwen3.5:9b', 12288, '00-20,35-45', 300, 120
WHERE EXISTS (SELECT 1 FROM plugins WHERE key = 'ai' AND enabled)
    AND NOT EXISTS (SELECT 1 FROM ai_settings);

-- +goose Down
SELECT 1;
