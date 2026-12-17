-- name: InsertDefaultCategories :exec
INSERT INTO amuniva.transaction_categories (space_id, kind, name)
SELECT sqlc.arg(space_id), defaults.kind, defaults.name
FROM ROWS FROM (
    unnest(sqlc.arg(kinds)::text[]),
    unnest(sqlc.arg(names)::text[])
) AS defaults(kind, name);
