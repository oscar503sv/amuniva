-- +goose Up
-- AMUNIVA: los días de corte y pago de tarjeta aceptan 1 a 31. Si un mes no
-- tiene ese día, el cálculo de fechas usa el último día del mes.
SET LOCAL lock_timeout = '5s';

ALTER TABLE amuniva.credit_card_details
    DROP CONSTRAINT credit_card_details_statement_day_check,
    DROP CONSTRAINT credit_card_details_due_day_check,
    ADD CONSTRAINT credit_card_details_statement_day_check CHECK (statement_day BETWEEN 1 AND 31),
    ADD CONSTRAINT credit_card_details_due_day_check CHECK (due_day BETWEEN 1 AND 31);

-- +goose Down
-- Restaurar el rango 1 a 28 solo si no hay días 29, 30 o 31 guardados.
-- Si existen, aborta la transacción completa con un mensaje explícito para
-- conservar los datos; en entornos compartidos aplica una corrección hacia
-- adelante en lugar de revertir.
SET LOCAL lock_timeout = '5s';
LOCK TABLE amuniva.credit_card_details IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (
        SELECT 1
        FROM amuniva.credit_card_details
        WHERE statement_day > 28 OR due_day > 28
    ) THEN
        RAISE EXCEPTION 'No se puede revertir 00022: existen días de tarjeta fuera del rango 1 a 28'
            USING ERRCODE = 'P0001';
    END IF;
END;
$$;
-- +goose StatementEnd

ALTER TABLE amuniva.credit_card_details
    DROP CONSTRAINT credit_card_details_statement_day_check,
    DROP CONSTRAINT credit_card_details_due_day_check,
    ADD CONSTRAINT credit_card_details_statement_day_check CHECK (statement_day BETWEEN 1 AND 28),
    ADD CONSTRAINT credit_card_details_due_day_check CHECK (due_day BETWEEN 1 AND 28);
