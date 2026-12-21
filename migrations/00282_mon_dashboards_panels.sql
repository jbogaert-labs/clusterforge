-- +goose Up
-- Dashboards get variables, a default time range and refresh, and a finer
-- grid: rows are a third of what they were, so the height of every
-- existing panel is tripled to keep its size.
ALTER TABLE mon_dashboards
    ADD COLUMN variables  jsonb NOT NULL DEFAULT '[]',
    ADD COLUMN time_range text  NOT NULL DEFAULT '6h',
    ADD COLUMN refresh    text  NOT NULL DEFAULT '1m';
UPDATE mon_dashboards SET widgets = (
    SELECT coalesce(jsonb_agg(w || jsonb_build_object('h', least(coalesce((w->>'h')::int, 2) * 3, 40)) ORDER BY i), '[]')
    FROM jsonb_array_elements(widgets) WITH ORDINALITY AS t(w, i)
) WHERE jsonb_array_length(widgets) > 0;

-- +goose Down
UPDATE mon_dashboards SET widgets = (
    SELECT coalesce(jsonb_agg((w - 'x' - 'y') || jsonb_build_object('h', greatest(least(((w->>'h')::int + 2) / 3, 8), 1)) ORDER BY i), '[]')
    FROM jsonb_array_elements(widgets) WITH ORDINALITY AS t(w, i)
) WHERE jsonb_array_length(widgets) > 0;
ALTER TABLE mon_dashboards DROP COLUMN variables, DROP COLUMN time_range, DROP COLUMN refresh;
