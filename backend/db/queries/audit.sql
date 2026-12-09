-- name: InsertAuditEvent :exec
INSERT INTO amuniva.audit_events (
    actor_user_id, action, resource_type, resource_id, space_id, request_id
)
VALUES ($1, $2, $3, $4, $5, $6);
