-- +goose Up
SET LOCAL lock_timeout = '5s';

-- Drenar el registro de versiones anteriores antes de migrar.
-- Snapshot histórico del catálogo Go al introducir AMU-108.
INSERT INTO amuniva.transaction_categories (space_id, kind, name)
SELECT s.id, c.kind, CASE u.preferred_locale WHEN 'en' THEN c.en ELSE c.es END
FROM amuniva.spaces AS s
JOIN amuniva.users AS u ON u.id = s.personal_owner_user_id
CROSS JOIN (VALUES
    ('EXPENSE', 'Comida', 'Food'),
    ('EXPENSE', 'Supermercado', 'Groceries'),
    ('EXPENSE', 'Transporte', 'Transport'),
    ('EXPENSE', 'Vivienda', 'Housing'),
    ('EXPENSE', 'Servicios', 'Utilities'),
    ('EXPENSE', 'Salud', 'Health'),
    ('EXPENSE', 'Educación', 'Education'),
    ('EXPENSE', 'Entretenimiento', 'Entertainment'),
    ('EXPENSE', 'Ropa', 'Clothing'),
    ('EXPENSE', 'Otros gastos', 'Other expenses'),
    ('INCOME', 'Salario', 'Salary'),
    ('INCOME', 'Negocio', 'Business'),
    ('INCOME', 'Regalos', 'Gifts'),
    ('INCOME', 'Otros ingresos', 'Other income')
) AS c (kind, es, en)
WHERE s.kind = 'PERSONAL'
  AND NOT EXISTS (SELECT 1 FROM amuniva.transaction_categories AS existing WHERE existing.space_id = s.id)
ON CONFLICT (space_id, kind, lower(name)) DO NOTHING;

-- +goose Down
-- Las categorías ya pueden haber cambiado o estar referenciadas por movimientos.
SELECT 1;
