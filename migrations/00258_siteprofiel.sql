-- +goose Up
-- Siteprofiel (20/12): de templates en de AI-instellingen hadden adressen
-- van één eigen netwerk als standaard (de LDAP-clients, het beheer-VLAN,
-- Ollama op de AI-machine, ntfy, het Domotica-net). Die standaarden zijn
-- nu leeg of neutraal (ollama.home.arpa). Een bestaand cluster dat zo'n
-- parameter nooit zelf invulde, gebruikte de oude standaard: die komt hier
-- vast in zijn spec, zodat er na de update niets verandert. Een waarde die
-- er al staat, blijft.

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

-- Home Assistant had altijd een regel naar 192.168.30.0/24 (Domotica); nu
-- is dat de nieuwe parameter domotica_net.
UPDATE clusters SET spec = jsonb_set(spec, '{params,domotica_net}', to_jsonb('192.168.30.0/24'::text), true)
WHERE template_name = 'home-assistant' AND jsonb_typeof(spec -> 'params') = 'object'
    AND coalesce(spec -> 'params' ->> 'domotica_net', '') = '';

-- De plugin ai zonder opgeslagen instellingen gebruikte de oude standaard
-- van Ollama: die wordt een opgeslagen instelling.
INSERT INTO ai_settings (id, ollama_url, model, num_ctx, windows, request_timeout_s, max_wait_min)
SELECT true, 'http://192.168.10.151:11434', 'qwen3.5:9b', 12288, '00-20,35-45', 300, 120
WHERE EXISTS (SELECT 1 FROM plugins WHERE key = 'ai' AND enabled)
    AND NOT EXISTS (SELECT 1 FROM ai_settings);

-- +goose Down
SELECT 1;
