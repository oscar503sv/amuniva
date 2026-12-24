-- name: InsertDefaultCategories :exec
INSERT INTO amuniva.transaction_categories (space_id, kind, name)
SELECT sqlc.arg(space_id), defaults.kind, defaults.name
FROM ROWS FROM (
    unnest(sqlc.arg(kinds)::text[]),
    unnest(sqlc.arg(names)::text[])
) AS defaults(kind, name);

-- name: LockDefaultCategoryTranslations :many
SELECT c.id, c.space_id, catalog.target_name::text AS target_name
FROM amuniva.spaces s
JOIN amuniva.space_memberships m ON m.space_id = s.id AND m.space_kind = s.kind
JOIN amuniva.transaction_categories c ON c.space_id = s.id
JOIN ROWS FROM (
    unnest(sqlc.arg(kinds)::text[]),
    unnest(sqlc.arg(source_names)::text[]),
    unnest(sqlc.arg(target_names)::text[])
) AS catalog(kind, source_name, target_name)
    ON c.kind = catalog.kind AND c.name = catalog.source_name
WHERE s.kind = 'PERSONAL' AND s.personal_owner_user_id = sqlc.arg(actor)
  AND m.user_id = sqlc.arg(actor) AND m.role = 'OWNER' AND m.status = 'ACTIVE'
  AND NOT EXISTS (
      SELECT 1 FROM amuniva.transaction_categories other
      WHERE other.space_id = c.space_id AND other.kind = c.kind
        AND lower(other.name) = lower(catalog.target_name)
  )
ORDER BY c.id
FOR NO KEY UPDATE OF c;

-- name: TranslateDefaultCategory :exec
UPDATE amuniva.transaction_categories SET name = $3 WHERE space_id = $1 AND id = $2;
