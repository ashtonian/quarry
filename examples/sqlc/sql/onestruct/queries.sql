-- The one-struct alternative: sqlc's generated Device is the resource's
-- type, its fields declared in Go (fleet.DefineModel).

-- name: GetDevice :one
SELECT * FROM devices
WHERE tenant_id = $1 AND id = $2;
