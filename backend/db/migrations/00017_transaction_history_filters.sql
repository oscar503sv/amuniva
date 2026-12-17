-- +goose Up
-- AMU-029: filtros de historial. El índice de tipo evita escaneos completos
-- cuando el filtro no encuentra filas (por ejemplo type=REVERSAL) y el de
-- categoría conserva el orden (effective_date DESC, id DESC) para keyset sin
-- ordenar todo el subconjunto. La cuenta ya usa sus índices existentes junto
-- con financial_transactions_history_idx.
-- Nota de orden: la rama paralela de AMU-109 usa 00016. En un entorno donde
-- 00017 ya se aplicó, 00016 debe entrar antes de ejecutar goose sin
-- allow-missing; desde una base vacía la secuencia actual aplica 00017 sin
-- problema porque el hueco no existe todavía en el directorio.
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
