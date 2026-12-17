-- +goose Up
-- AMU-029: filtros de historial. El índice de tipo evita escaneos completos
-- cuando el filtro no encuentra filas (por ejemplo type=REVERSAL) y el de
-- categoría conserva el orden (effective_date DESC, id DESC) para keyset sin
-- ordenar todo el subconjunto. La cuenta ya usa sus índices existentes junto
-- con financial_transactions_history_idx.
-- La secuencia es contigua: 00016 (AMU-109) ya precede a esta migración, así
-- que no hay hueco de versiones.
SET lock_timeout = '5s';

CREATE INDEX financial_transactions_history_kind_idx
    ON amuniva.financial_transactions (space_id, kind, effective_date DESC, id DESC);
CREATE INDEX financial_transactions_history_category_idx
    ON amuniva.financial_transactions (space_id, category_id, effective_date DESC, id DESC)
    WHERE category_id IS NOT NULL;

-- +goose Down
-- Retirar índices es reversible y no toca datos ni constraints.
SET lock_timeout = '5s';

DROP INDEX amuniva.financial_transactions_history_category_idx;
DROP INDEX amuniva.financial_transactions_history_kind_idx;
