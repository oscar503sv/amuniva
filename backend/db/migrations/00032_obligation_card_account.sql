-- +goose Up
-- ADR-036/043 (enmienda 2026-12-19, AMUNI-144): obligación ligada a tarjeta.
SET LOCAL lock_timeout = '5s';

ALTER TABLE amuniva.obligations
    ADD COLUMN card_account_id uuid,
    ADD CONSTRAINT obligations_card_account_fkey FOREIGN KEY (card_account_id, space_id)
        REFERENCES amuniva.financial_accounts (id, space_id) ON DELETE RESTRICT,
    ADD CONSTRAINT obligations_card_not_loan_check CHECK (
        loan_account_id IS NULL OR card_account_id IS NULL
    );
CREATE INDEX obligations_card_account_idx ON amuniva.obligations (card_account_id)
    WHERE card_account_id IS NOT NULL;
GRANT SELECT (card_account_id), INSERT (card_account_id), UPDATE (card_account_id)
    ON amuniva.obligations TO app_runtime;

-- +goose StatementBegin
CREATE FUNCTION amuniva.validate_obligation_card_account() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF NEW.card_account_id IS NULL THEN
        RETURN NEW;
    END IF;
    PERFORM 1
    FROM amuniva.financial_accounts AS f
    WHERE f.id = NEW.card_account_id AND f.space_id = NEW.space_id
        AND f.kind = 'CREDIT_CARD';
    IF NOT FOUND THEN
        RAISE EXCEPTION 'La obligación solo admite una tarjeta de crédito del mismo espacio'
            USING ERRCODE = '23514', CONSTRAINT = 'obligations_card_account_kind_check';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.validate_obligation_card_account() FROM PUBLIC;
CREATE TRIGGER obligations_validate_card_account
    BEFORE INSERT OR UPDATE OF card_account_id, space_id ON amuniva.obligations
    FOR EACH ROW EXECUTE FUNCTION amuniva.validate_obligation_card_account();

-- +goose Down
-- Solo para desarrollo/CI vacíos. En despliegues con datos se corrige hacia adelante.
SET LOCAL lock_timeout = '5s';

-- +goose StatementBegin
DO $$
BEGIN
    LOCK TABLE amuniva.obligations IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM amuniva.obligations WHERE card_account_id IS NOT NULL) THEN
        RAISE EXCEPTION 'Existen obligaciones ligadas a tarjeta; corrige con una migración nueva';
    END IF;
END;
$$;
-- +goose StatementEnd

DROP TRIGGER obligations_validate_card_account ON amuniva.obligations;
DROP FUNCTION amuniva.validate_obligation_card_account();
DROP INDEX amuniva.obligations_card_account_idx;
ALTER TABLE amuniva.obligations
    DROP CONSTRAINT obligations_card_not_loan_check,
    DROP CONSTRAINT obligations_card_account_fkey,
    DROP COLUMN card_account_id;
