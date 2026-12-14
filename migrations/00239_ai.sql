-- +goose Up
-- Plugin ai (Jonas 7/12): een AI-assistent bij "Wat moet ik doen" en een
-- AI-scan met het lokale model (Ollama, Qwen) op de AI-machine. Het model
-- leest ClusterForge via vaste tools en stelt acties voor; elke actie wacht
-- op een bevestiging van een beheerder. Alles wat de AI leest, voorstelt of
-- doet, staat in ai_audit. ClusterForge werkt volledig zonder deze tabellen.

-- De instellingen: één rij.
CREATE TABLE ai_settings (
    id                boolean PRIMARY KEY DEFAULT true CHECK (id),
    -- Het adres van Ollama, zoals http://192.168.10.151:11434.
    ollama_url        text NOT NULL,
    -- Het model; ClusterForge laadt of haalt nooit een ander model.
    model             text NOT NULL,
    -- De contextgrootte (num_ctx). Dezelfde als de andere gebruikers van
    -- het model, anders laadt Ollama het model opnieuw.
    num_ctx           integer NOT NULL CHECK (num_ctx BETWEEN 2048 AND 262144),
    -- De minuten van elk uur waarin ClusterForge de GPU mag gebruiken,
    -- zoals 00-20,35-45; leeg of * is altijd.
    windows           text NOT NULL DEFAULT '',
    -- Hoe lang één antwoord van het model mag duren, in seconden.
    request_timeout_s integer NOT NULL CHECK (request_timeout_s BETWEEN 10 AND 3600),
    -- Hoe lang een vraag of scan in de wachtrij mag staan, in minuten.
    max_wait_min      integer NOT NULL CHECK (max_wait_min BETWEEN 1 AND 1440),
    -- Het model aan het einde van het venster uit de GPU laten gaan
    -- (keep_alive tot het einde van het venster).
    release_at_end    boolean NOT NULL DEFAULT true,
    -- De AI mag een shellcommando voorstellen (altijd met bevestiging).
    allow_commands    boolean NOT NULL DEFAULT false,
    -- Viewers mogen vragen stellen (alleen lezen, zonder acties).
    viewer_access     boolean NOT NULL DEFAULT false,
    updated_at        timestamptz NOT NULL DEFAULT now(),
    updated_by        uuid REFERENCES users (id) ON DELETE SET NULL
);

-- Gesprekken met de assistent, per gebruiker.
CREATE TABLE ai_conversations (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id    uuid REFERENCES users (id) ON DELETE CASCADE,
    title      text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ai_conversations_user_idx ON ai_conversations (user_id, updated_at DESC);

-- De berichten van een gesprek: de vraag en het antwoord. meta zegt bij een
-- antwoord wat de AI las, welke acties hij voorstelde en met welk model.
CREATE TABLE ai_messages (
    id              bigserial PRIMARY KEY,
    conversation_id uuid NOT NULL REFERENCES ai_conversations (id) ON DELETE CASCADE,
    role            text NOT NULL CHECK (role IN ('user', 'assistant')),
    content         text NOT NULL,
    meta            jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ai_messages_conversation_idx ON ai_messages (conversation_id, id);

-- De wachtrij: een vraag of een scan wacht op een venster van de GPU.
CREATE TABLE ai_jobs (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    kind            text NOT NULL CHECK (kind IN ('ask', 'scan')),
    status          text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'running', 'done', 'failed', 'timeout', 'canceled')),
    user_id         uuid REFERENCES users (id) ON DELETE SET NULL,
    conversation_id uuid REFERENCES ai_conversations (id) ON DELETE CASCADE,
    input           text NOT NULL DEFAULT '',
    -- Wat een lopende vraag nu doet (lezen, denken, voorstellen), voor de
    -- webinterface.
    state           jsonb NOT NULL DEFAULT '{}'::jsonb,
    attempts        integer NOT NULL DEFAULT 0,
    error           text NOT NULL DEFAULT '',
    result_id       uuid,
    created_at      timestamptz NOT NULL DEFAULT now(),
    deadline        timestamptz NOT NULL,
    started_at      timestamptz,
    heartbeat_at    timestamptz,
    finished_at     timestamptz
);
CREATE INDEX ai_jobs_queue_idx ON ai_jobs (created_at) WHERE status IN ('queued', 'running');
CREATE INDEX ai_jobs_created_idx ON ai_jobs (created_at DESC);

-- Een AI-scan: de samenvatting en de bevindingen met hun impact en fix.
CREATE TABLE ai_scans (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    job_id      uuid REFERENCES ai_jobs (id) ON DELETE SET NULL,
    user_id     uuid REFERENCES users (id) ON DELETE SET NULL,
    model       text NOT NULL DEFAULT '',
    summary     text NOT NULL DEFAULT '',
    findings    jsonb NOT NULL DEFAULT '[]'::jsonb,
    -- Hoeveel tekens van de toestand van ClusterForge het model kreeg, en
    -- welke delen wegvielen omdat de context vol was.
    input_chars integer NOT NULL DEFAULT 0,
    dropped     text[] NOT NULL DEFAULT '{}',
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ai_scans_created_idx ON ai_scans (created_at DESC);

-- Een actie die de AI voorstelde (assistent, scan of API). Ze gebeurt pas
-- als een beheerder ze bevestigt, met dezelfde controles als in de
-- webinterface (prod: de slug overtikken, tweestapsverificatie).
CREATE TABLE ai_actions (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    source          text NOT NULL CHECK (source IN ('assistant', 'scan', 'api')),
    tool            text NOT NULL,
    title           text NOT NULL,
    reason          text NOT NULL DEFAULT '',
    risk            text NOT NULL CHECK (risk IN ('laag', 'middel', 'hoog')),
    args            jsonb NOT NULL DEFAULT '{}'::jsonb,
    method          text NOT NULL,
    path            text NOT NULL,
    body            jsonb,
    -- Wie de AI liet voorstellen: een gebruiker (assistent, scan) of een
    -- API-token.
    user_id         uuid REFERENCES users (id) ON DELETE SET NULL,
    token_id        uuid REFERENCES api_tokens (id) ON DELETE SET NULL,
    conversation_id uuid REFERENCES ai_conversations (id) ON DELETE SET NULL,
    scan_id         uuid REFERENCES ai_scans (id) ON DELETE SET NULL,
    status          text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'running', 'done', 'failed', 'rejected', 'expired')),
    decided_by      uuid REFERENCES users (id) ON DELETE SET NULL,
    decided_at      timestamptz,
    result_status   integer,
    result          jsonb,
    job_id          uuid,
    created_at      timestamptz NOT NULL DEFAULT now(),
    expires_at      timestamptz NOT NULL
);
CREATE INDEX ai_actions_status_idx ON ai_actions (status, created_at DESC);
CREATE INDEX ai_actions_scan_idx ON ai_actions (scan_id) WHERE scan_id IS NOT NULL;
CREATE INDEX ai_actions_conversation_idx ON ai_actions (conversation_id) WHERE conversation_id IS NOT NULL;
CREATE INDEX ai_actions_token_idx ON ai_actions (token_id, created_at DESC) WHERE token_id IS NOT NULL;

-- Het auditlog van de AI: elke tool die hij las, elke vraag aan het model,
-- elk voorstel, elke bevestiging en weigering. 90 dagen.
CREATE TABLE ai_audit (
    id          bigserial PRIMARY KEY,
    at          timestamptz NOT NULL DEFAULT now(),
    source      text NOT NULL CHECK (source IN ('assistant', 'scan', 'api', 'gui')),
    kind        text NOT NULL CHECK (kind IN ('read', 'model', 'propose', 'execute', 'reject')),
    tool        text NOT NULL DEFAULT '',
    args        jsonb NOT NULL DEFAULT '{}'::jsonb,
    ok          boolean NOT NULL,
    status      integer NOT NULL DEFAULT 0,
    error       text NOT NULL DEFAULT '',
    duration_ms integer NOT NULL DEFAULT 0,
    user_id     uuid REFERENCES users (id) ON DELETE SET NULL,
    token_id    uuid REFERENCES api_tokens (id) ON DELETE SET NULL,
    token_name  text NOT NULL DEFAULT '',
    job_id      uuid,
    action_id   uuid,
    ip          text NOT NULL DEFAULT ''
);
CREATE INDEX ai_audit_at_idx ON ai_audit (at DESC);

-- Plugin ollama-toegang (Jonas 7/12): de nodes van het mediacluster (en
-- ClusterForge zelf, met de plugin ai) mogen naar Ollama op de AI-machine:
-- alleen de Ollama-poort, alleen vanaf die nodes. ClusterForge houdt daarvoor
-- eigen firewallregels bij op de AI-machine (als die een node is, met
-- firewallbeheer); Ollama zelf beheert het niet. Eén rij.
CREATE TABLE ollama_access_settings (
    id            boolean PRIMARY KEY DEFAULT true CHECK (id),
    -- Andere adressen of netwerken die ook naar Ollama mogen, zoals een
    -- andere gebruiker van het model.
    extra_sources text[] NOT NULL DEFAULT '{}',
    -- De rest dicht: alleen de toegelaten bronnen bereiken de poort.
    -- Standaard uit: de AI-machine wordt elders beheerd en een andere
    -- gebruiker van Ollama (zoals de pentest) mag niet plots dicht staan.
    only_allowed  boolean NOT NULL DEFAULT false,
    updated_at    timestamptz NOT NULL DEFAULT now(),
    updated_by    uuid REFERENCES users (id) ON DELETE SET NULL
);

-- +goose Down
DROP TABLE ollama_access_settings;
DROP TABLE ai_audit;
DROP TABLE ai_actions;
DROP TABLE ai_scans;
DROP TABLE ai_jobs;
DROP TABLE ai_messages;
DROP TABLE ai_conversations;
DROP TABLE ai_settings;
