-- name: ListCertNodes :many
-- De servercertificaten die de agents op de nodes vonden, met het cluster.
SELECT n.id, n.hostname, n.cluster_id,
       coalesce(c.name, '')::text AS cluster_name, coalesce(c.slug, '')::text AS cluster_slug,
       coalesce(c.environment::text, '')::text AS environment,
       coalesce(f.facts -> 'certificates', '[]'::jsonb)::jsonb AS certificates,
       f.collected_at
FROM nodes n
JOIN node_facts f ON f.node_id = n.id
LEFT JOIN clusters c ON c.id = n.cluster_id
ORDER BY n.hostname;
