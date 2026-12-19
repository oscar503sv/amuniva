-- +goose Up
SET LOCAL lock_timeout = '5s';

ALTER TABLE amuniva.credit_card_details
    ADD COLUMN card_color text NOT NULL DEFAULT 'green' CONSTRAINT credit_card_details_card_color_check
        CHECK (card_color IN ('green', 'sage', 'moss', 'clay', 'terracotta', 'sand', 'ocean', 'plum', 'charcoal'));

REVOKE SELECT, INSERT ON amuniva.credit_card_details FROM app_runtime;
GRANT SELECT (financial_account_id, account_kind, credit_limit_minor, statement_day, due_day, card_color),
    INSERT (financial_account_id, account_kind, credit_limit_minor, statement_day, due_day, card_color),
    UPDATE (card_color)
    ON amuniva.credit_card_details TO app_runtime;

-- +goose Down
-- Development/CI only. Deployed environments roll forward.
SET LOCAL lock_timeout = '5s';

-- +goose StatementBegin
DO $$
BEGIN
    LOCK TABLE amuniva.credit_card_details IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM amuniva.credit_card_details WHERE card_color <> 'green') THEN
        RAISE EXCEPTION 'Cannot drop saved credit card colors';
    END IF;
END;
$$;
-- +goose StatementEnd

REVOKE SELECT (financial_account_id, account_kind, credit_limit_minor, statement_day, due_day, card_color),
    INSERT (financial_account_id, account_kind, credit_limit_minor, statement_day, due_day, card_color),
    UPDATE (card_color)
    ON amuniva.credit_card_details FROM app_runtime;
ALTER TABLE amuniva.credit_card_details DROP COLUMN card_color;
GRANT SELECT, INSERT ON amuniva.credit_card_details TO app_runtime;
