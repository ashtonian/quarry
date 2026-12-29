-- The fixed queries sqlc owns: the audit trail quarry does not model, and
-- reports over it. Each names its tenant itself: quarry's scope holds
-- quarry's statements alone.

-- name: InsertAudit :exec
INSERT INTO device_audit (tenant_id, device_id, action, actor, at)
VALUES ($1, $2, $3, $4, $5);

-- name: PruneAudit :exec
DELETE FROM device_audit
WHERE device_audit.tenant_id = $1 AND device_audit.device_id = $2
  AND device_audit.id <= (
      SELECT older.id FROM device_audit AS older
      WHERE older.tenant_id = $1 AND older.device_id = $2
      ORDER BY older.id DESC LIMIT 1 OFFSET 100
  );

-- name: AuditTrail :many
SELECT id, action, actor, at
FROM device_audit
WHERE tenant_id = $1 AND device_id = $2
ORDER BY id DESC LIMIT 100;

-- name: ActivityByActor :many
SELECT actor, count(*) AS changes, max(at)::timestamptz AS last_change
FROM (
    SELECT actor, at FROM device_audit
    WHERE tenant_id = $1
    ORDER BY id DESC LIMIT 100
) AS recent
GROUP BY actor
ORDER BY changes DESC, actor;

-- name: UnchangedDevices :many
SELECT d.*
FROM devices d
WHERE d.tenant_id = $1 AND d.version = 1
ORDER BY d.id LIMIT 100;

-- name: UnchangedDevicesAfter :many
SELECT d.*
FROM devices d
WHERE d.tenant_id = $1
  AND d.version = 1 AND d.id > $2
ORDER BY d.id LIMIT 100;
