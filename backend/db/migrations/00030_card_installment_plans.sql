-- +goose Up
-- ADR-043: compras a cuotas en tarjetas de crédito.
SET LOCAL lock_timeout = '5s';

CREATE TABLE amuniva.card_installment_plans (
    transaction_id bigint CONSTRAINT card_installment_plans_pkey PRIMARY KEY,
    space_id uuid NOT NULL,
    installment_count smallint NOT NULL,
    installment_minor bigint NOT NULL,
    first_installment_date date NOT NULL,
    annual_rate_e4 integer,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT card_installment_plans_count_check CHECK (installment_count BETWEEN 2 AND 60),
    CONSTRAINT card_installment_plans_installment_check CHECK (installment_minor BETWEEN 1 AND 100000000000000),
    CONSTRAINT card_installment_plans_date_check CHECK (
        isfinite(first_installment_date)
        AND first_installment_date BETWEEN DATE '1900-01-01' AND DATE '9999-12-31'
    ),
    CONSTRAINT card_installment_plans_rate_check CHECK (annual_rate_e4 IS NULL OR annual_rate_e4 BETWEEN 0 AND 9999999),
    CONSTRAINT card_installment_plans_transaction_fkey FOREIGN KEY (transaction_id, space_id)
        REFERENCES amuniva.financial_transactions (id, space_id) ON DELETE RESTRICT
);

-- +goose StatementBegin
CREATE FUNCTION amuniva.validate_card_installment_plan() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM amuniva.financial_transactions AS t
        JOIN amuniva.financial_accounts AS f
          ON f.id = t.primary_account_id AND f.space_id = t.space_id
        WHERE t.id = NEW.transaction_id AND t.space_id = NEW.space_id
          AND t.kind = 'EXPENSE' AND f.kind = 'CREDIT_CARD'
    ) THEN
        RAISE EXCEPTION 'El plan de cuotas requiere una compra con tarjeta de crédito del mismo espacio'
            USING ERRCODE = 'AM121', CONSTRAINT = 'card_installment_plans_purchase_check';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.validate_card_installment_plan() FROM PUBLIC;

CREATE TRIGGER card_installment_plans_validate_purchase BEFORE INSERT ON amuniva.card_installment_plans
    FOR EACH ROW EXECUTE FUNCTION amuniva.validate_card_installment_plan();
CREATE TRIGGER card_installment_plans_reject_mutation BEFORE UPDATE OR DELETE ON amuniva.card_installment_plans
    FOR EACH ROW EXECUTE FUNCTION amuniva.prevent_event_mutation();
CREATE TRIGGER card_installment_plans_reject_truncate BEFORE TRUNCATE ON amuniva.card_installment_plans
    FOR EACH STATEMENT EXECUTE FUNCTION amuniva.prevent_event_mutation();

-- La escritura directa no se concede: solo esta fachada crea el plan dentro
-- de la misma transacción que la compra.
-- +goose StatementBegin
CREATE FUNCTION amuniva.create_card_installment_plan(
    p_space_id uuid, p_actor_user_id uuid, p_transaction_public_id uuid,
    p_installment_count smallint, p_installment_minor bigint,
    p_first_installment_date date, p_annual_rate_e4 integer
) RETURNS void
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    target_transaction_id bigint;
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM amuniva.spaces AS s
        WHERE s.id = p_space_id AND s.kind = 'PERSONAL' AND s.personal_owner_user_id = p_actor_user_id
    ) THEN
        RAISE EXCEPTION 'El actor debe ser titular del espacio personal' USING ERRCODE = 'AM107';
    END IF;
    IF p_transaction_public_id IS NULL
        OR p_installment_count IS NULL OR p_installment_count NOT BETWEEN 2 AND 60
        OR p_installment_minor IS NULL OR p_installment_minor NOT BETWEEN 1 AND 100000000000000
        OR p_first_installment_date IS NULL OR NOT pg_catalog.isfinite(p_first_installment_date)
        OR p_first_installment_date NOT BETWEEN DATE '1900-01-01' AND DATE '9999-12-31'
        OR (p_annual_rate_e4 IS NOT NULL AND p_annual_rate_e4 NOT BETWEEN 0 AND 9999999) THEN
        RAISE EXCEPTION 'Los datos del plan de cuotas son inválidos' USING ERRCODE = 'AM102';
    END IF;

    SELECT t.id INTO target_transaction_id
    FROM amuniva.financial_transactions AS t
    JOIN amuniva.financial_accounts AS f
      ON f.id = t.primary_account_id AND f.space_id = t.space_id
    WHERE t.public_id = p_transaction_public_id AND t.space_id = p_space_id
      AND t.kind = 'EXPENSE' AND f.kind = 'CREDIT_CARD'
      AND NOT EXISTS (
          SELECT 1 FROM amuniva.financial_transactions AS r
          WHERE r.reversal_of_transaction_id = t.id AND r.space_id = t.space_id
      );
    IF NOT FOUND THEN
        RAISE EXCEPTION 'El plan de cuotas requiere una compra con tarjeta de crédito del mismo espacio'
            USING ERRCODE = 'AM121', CONSTRAINT = 'card_installment_plans_purchase_check';
    END IF;

    INSERT INTO amuniva.card_installment_plans
        (transaction_id, space_id, installment_count, installment_minor,
         first_installment_date, annual_rate_e4)
    VALUES (target_transaction_id, p_space_id, p_installment_count, p_installment_minor,
            p_first_installment_date, p_annual_rate_e4);
END;
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION amuniva.create_card_installment_plan(
    uuid, uuid, uuid, smallint, bigint, date, integer
) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.create_card_installment_plan(
    uuid, uuid, uuid, smallint, bigint, date, integer
) TO app_runtime;

GRANT SELECT ON amuniva.card_installment_plans TO app_runtime;

-- +goose Down
-- Solo para desarrollo/CI vacíos. En despliegues con datos se corrige hacia adelante.
SET LOCAL lock_timeout = '5s';

-- +goose StatementBegin
DO $$
BEGIN
    LOCK TABLE amuniva.card_installment_plans IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM amuniva.card_installment_plans) THEN
        RAISE EXCEPTION 'Existen planes de cuotas; corrige con una migración nueva';
    END IF;
END;
$$;
-- +goose StatementEnd

DROP TRIGGER card_installment_plans_reject_truncate ON amuniva.card_installment_plans;
DROP TRIGGER card_installment_plans_reject_mutation ON amuniva.card_installment_plans;
DROP TRIGGER card_installment_plans_validate_purchase ON amuniva.card_installment_plans;
DROP FUNCTION amuniva.validate_card_installment_plan();
DROP FUNCTION amuniva.create_card_installment_plan(uuid, uuid, uuid, smallint, bigint, date, integer);
DROP TABLE amuniva.card_installment_plans;
