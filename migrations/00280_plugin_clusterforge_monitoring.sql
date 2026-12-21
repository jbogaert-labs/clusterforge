-- +goose Up
-- The monitoring plugin is now called ClusterForge Monitoring, with the key
-- clusterforge-monitoring. Keep whether it was on or off; the plugin code
-- also accepts the old key.
UPDATE plugins SET key = 'clusterforge-monitoring'
WHERE key = 'monitoring' AND NOT EXISTS (SELECT 1 FROM plugins WHERE key = 'clusterforge-monitoring');
DELETE FROM plugins WHERE key = 'monitoring';

-- +goose Down
UPDATE plugins SET key = 'monitoring'
WHERE key = 'clusterforge-monitoring' AND NOT EXISTS (SELECT 1 FROM plugins WHERE key = 'monitoring');
DELETE FROM plugins WHERE key = 'clusterforge-monitoring';
