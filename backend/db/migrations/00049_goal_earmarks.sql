-- +goose Up
SET LOCAL lock_timeout = '5s';

ALTER TABLE amuniva.goal_contributions
    ADD COLUMN financial_account_id uuid,
    ADD CONSTRAINT goal_contributions_account_fk FOREIGN KEY (financial_account_id, space_id)
        REFERENCES amuniva.financial_accounts (id, space_id) ON DELETE RESTRICT;

CREATE INDEX goal_contributions_account_idx
    ON amuniva.goal_contributions (financial_account_id, space_id, goal_id);

GRANT SELECT (financial_account_id), INSERT (financial_account_id)
    ON amuniva.goal_contributions TO app_runtime;

CREATE VIEW amuniva.goal_earmarks WITH (security_invoker = true) AS
SELECT space_id, financial_account_id, goal_id,
       sum(CASE WHEN kind = 'CONTRIBUTION' THEN amount_minor ELSE -amount_minor END)::bigint AS amount_minor
FROM amuniva.goal_contributions
WHERE financial_account_id IS NOT NULL AND voided_at IS NULL
GROUP BY space_id, financial_account_id, goal_id;

GRANT SELECT ON amuniva.goal_earmarks TO app_runtime;

-- +goose Down
-- Keep the schema and correct forward once account-backed history exists.
SET LOCAL lock_timeout = '5s';

-- +goose StatementBegin
DO $$
BEGIN
    LOCK TABLE amuniva.goal_contributions IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM amuniva.goal_contributions WHERE financial_account_id IS NOT NULL) THEN
        RAISE EXCEPTION 'Cannot discard account-backed goal history';
    END IF;
END;
$$;
-- +goose StatementEnd

DROP VIEW amuniva.goal_earmarks;
DROP INDEX amuniva.goal_contributions_account_idx;
ALTER TABLE amuniva.goal_contributions DROP COLUMN financial_account_id;
