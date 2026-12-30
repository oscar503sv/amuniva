-- +goose Up
SET LOCAL lock_timeout = '5s';

CREATE TABLE amuniva.plus_orders (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    buyer uuid REFERENCES amuniva.users(id),
    term text NOT NULL,
    amount_minor bigint NOT NULL,
    currency text NOT NULL DEFAULT 'USD' CHECK (currency='USD'),
    live boolean NOT NULL,
    created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    expires_at timestamptz NOT NULL DEFAULT statement_timestamp()+interval '30 minutes',
    status text NOT NULL DEFAULT 'PENDING' CHECK (status IN ('PENDING','REPLACED','PAID','EXPIRED')),
    link_id bigint UNIQUE CHECK (link_id>0),
    link_url text,
    next_check timestamptz DEFAULT statement_timestamp()+interval '2 minutes',
    checks integer NOT NULL DEFAULT 0,
    CHECK ((term='MONTH' AND amount_minor=699) OR (term='YEAR' AND amount_minor=5999)),
    CHECK (link_url IS NULL OR (link_id IS NOT NULL AND length(link_url)<=2048))
);
CREATE UNIQUE INDEX plus_pending ON amuniva.plus_orders(buyer) WHERE status='PENDING';
CREATE INDEX plus_by_buyer ON amuniva.plus_orders(buyer,created_at);
CREATE INDEX plus_due ON amuniva.plus_orders(next_check) WHERE buyer IS NOT NULL AND next_check IS NOT NULL;
CREATE INDEX plus_mode ON amuniva.plus_orders(live);

-- Only a verified approval is recorded. The period, if any, is part of that immutable fact.
CREATE TABLE amuniva.plus_payments (
    transaction_id uuid PRIMARY KEY,
    order_id uuid NOT NULL REFERENCES amuniva.plus_orders(id),
    recorded_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    amount_minor bigint NOT NULL CHECK (amount_minor>=0),
    currency text NOT NULL DEFAULT 'USD' CHECK (currency='USD'),
    live boolean NOT NULL,
    review text CHECK (review IN ('MODE','AMOUNT','DUPLICATE','PURGED','METHOD')),
    starts_at timestamptz,
    ends_at timestamptz,
    CHECK ((review IS NULL AND starts_at IS NOT NULL AND ends_at IS NOT NULL AND ends_at>starts_at)
        OR (review IS NOT NULL AND starts_at IS NULL AND ends_at IS NULL))
);
CREATE UNIQUE INDEX plus_one_period ON amuniva.plus_payments(order_id) WHERE review IS NULL;
CREATE INDEX plus_by_order ON amuniva.plus_payments(order_id,recorded_at);
-- Future full refunds are appended, never updates of amounts or dates.
CREATE TABLE amuniva.plus_refunds (
    transaction_id uuid PRIMARY KEY REFERENCES amuniva.plus_payments(transaction_id),
    refunded_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    reason text NOT NULL CHECK(reason IN ('REQUEST','DUPLICATE','ERROR'))
);

CREATE VIEW amuniva.plus_periods AS
SELECT o.buyer,p.starts_at,p.ends_at FROM amuniva.plus_orders o
JOIN amuniva.plus_payments p ON p.order_id=o.id AND p.review IS NULL
WHERE o.buyer IS NOT NULL AND NOT EXISTS
 (SELECT FROM amuniva.plus_refunds r WHERE r.transaction_id=p.transaction_id);

CREATE OR REPLACE VIEW amuniva.space_plans AS
SELECT s.id AS space_id,
 CASE WHEN g.id IS NOT NULL OR EXISTS (
    SELECT FROM amuniva.space_memberships m JOIN amuniva.users u ON u.id=m.user_id AND u.status='ACTIVE'
    JOIN amuniva.plus_periods p ON p.buyer=m.user_id
    WHERE m.space_id=s.id AND m.status='ACTIVE'
      AND (s.kind='HOUSEHOLD' OR s.personal_owner_user_id=m.user_id)
      AND p.starts_at<=statement_timestamp() AND p.ends_at>statement_timestamp()-interval '72 hours'
 ) THEN 'PLUS' ELSE 'FREE' END AS plan, coalesce(g.version,1) AS version,
 g.id AS manual_grant_id,g.expires_at AS manual_expires_at
FROM amuniva.spaces s LEFT JOIN amuniva.plan_grants g
  ON g.space_id=s.id AND g.revoked_at IS NULL AND NOT g.expired
 AND g.starts_at<=statement_timestamp() AND (g.expires_at IS NULL OR g.expires_at>statement_timestamp());

GRANT SELECT(id,buyer,term,amount_minor,currency,live,created_at,expires_at,status,link_id,link_url),
 INSERT(buyer,term,amount_minor,live), UPDATE(status) ON amuniva.plus_orders TO app_runtime;
GRANT SELECT(transaction_id,order_id,recorded_at,amount_minor,currency,review,starts_at,ends_at)
 ON amuniva.plus_payments TO app_runtime;
GRANT SELECT(transaction_id,refunded_at) ON amuniva.plus_refunds TO app_runtime;
GRANT SELECT ON amuniva.plus_periods TO app_runtime;

CREATE UNIQUE INDEX plus_events ON amuniva.outbox_events(event_type,aggregate_public_id)
 WHERE event_type LIKE 'plus.%';

-- +goose StatementBegin
CREATE FUNCTION amuniva.plus_link(ref uuid, link bigint, destination text, production boolean)
RETURNS boolean LANGUAGE sql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
 UPDATE amuniva.plus_orders SET link_id=link,link_url=CASE WHEN status='PENDING' THEN destination END
 WHERE id=ref AND buyer IS NOT NULL AND live=production AND (link_id IS NULL OR link_id=link)
 RETURNING status='PENDING' AND expires_at>statement_timestamp()
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION amuniva.plus_enqueue(tx uuid) RETURNS void LANGUAGE sql SECURITY DEFINER
SET search_path=pg_catalog,pg_temp AS $$
 INSERT INTO amuniva.outbox_events(event_type,aggregate_type,aggregate_public_id,payload)
 SELECT 'plus.verify','wompi',tx,'{}' WHERE NOT EXISTS
 (SELECT FROM amuniva.plus_payments WHERE transaction_id=tx) ON CONFLICT DO NOTHING
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION amuniva.plus_confirm(ref uuid, tx uuid, cents bigint, real_payment boolean,
    production boolean, card boolean, actor uuid)
RETURNS text LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
    o amuniva.plus_orders;
    owner_id uuid;
    personal uuid;
    gift timestamptz;
    last_end timestamptz;
    beginning timestamptz;
    ending timestamptz;
    reason text;
    result text;
    instant timestamptz;
BEGIN
    SELECT buyer INTO owner_id FROM amuniva.plus_orders WHERE id=ref;
    IF NOT FOUND OR (actor IS NOT NULL AND actor IS DISTINCT FROM owner_id) THEN RETURN 'INCOMPLETE'; END IF;
    -- Same order as erasure and administrative grants. Refresh snapshots after waiting.
    PERFORM FROM amuniva.users WHERE id=owner_id FOR UPDATE;
    SELECT id INTO personal FROM amuniva.spaces WHERE personal_owner_user_id=owner_id AND kind='PERSONAL';
    PERFORM pg_advisory_xact_lock(hashtextextended('personal-plan:'||personal::text,0));
    SELECT * INTO o FROM amuniva.plus_orders WHERE id=ref FOR UPDATE;
    IF actor IS NOT NULL AND (actor IS DISTINCT FROM o.buyer OR NOT EXISTS
        (SELECT FROM amuniva.users WHERE id=actor AND status='ACTIVE')) THEN RETURN 'INCOMPLETE'; END IF;
    SELECT CASE WHEN order_id=ref AND review IS NULL AND NOT EXISTS
       (SELECT FROM amuniva.plus_refunds WHERE transaction_id=tx) THEN 'CONFIRMED' ELSE 'INCOMPLETE' END
       INTO result FROM amuniva.plus_payments WHERE transaction_id=tx;
    IF FOUND THEN RETURN result; END IF;
    instant := clock_timestamp();
    reason := CASE WHEN o.buyer IS NULL THEN 'PURGED'
        WHEN real_payment IS DISTINCT FROM production OR o.live IS DISTINCT FROM production THEN 'MODE'
        WHEN cents<>o.amount_minor THEN 'AMOUNT' WHEN card IS NOT TRUE THEN 'METHOD'
        WHEN EXISTS(SELECT FROM amuniva.plus_payments WHERE order_id=ref AND review IS NULL) THEN 'DUPLICATE' END;
    IF reason IS NULL THEN
        SELECT manual_expires_at INTO gift FROM amuniva.space_plans WHERE space_id=personal;
        SELECT max(ends_at) INTO last_end FROM amuniva.plus_periods
            WHERE buyer=o.buyer AND ends_at>instant-interval '72 hours';
        beginning := greatest(coalesce(last_end,instant),gift);
        ending := ((beginning AT TIME ZONE 'UTC') + CASE WHEN o.term='MONTH' THEN interval '1 month'
                    ELSE interval '12 months' END) AT TIME ZONE 'UTC';
    END IF;
    INSERT INTO amuniva.plus_payments(transaction_id,order_id,recorded_at,amount_minor,live,review,starts_at,ends_at)
      VALUES(tx,ref,instant,cents,real_payment,reason,beginning,ending) ON CONFLICT DO NOTHING;
    IF NOT FOUND OR reason IS NOT NULL THEN RETURN 'INCOMPLETE'; END IF;
    UPDATE amuniva.plus_orders SET status='PAID',link_url=NULL WHERE id=ref;
    INSERT INTO amuniva.outbox_events(event_type,aggregate_type,aggregate_public_id,payload,available_at)
      SELECT kind,'plus_order',ref,'{}',due FROM (VALUES
        ('plus.receipt',instant),('plus.week',ending-interval '168 hours'),
        ('plus.day',ending-interval '24 hours'),('plus.expiry',ending)) AS dates(kind,due);
    RETURN 'CONFIRMED';
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION amuniva.plus_notice(ev uuid,ref uuid,kind text)
RETURNS TABLE(recipient text,locale text,deadline timestamptz) LANGUAGE sql SECURITY DEFINER
SET search_path=pg_catalog,pg_temp AS $$
 SELECT u.email::text,u.preferred_locale,p.ends_at FROM amuniva.outbox_events e
 JOIN amuniva.plus_orders o ON o.id=e.aggregate_public_id
 JOIN amuniva.users u ON u.id=o.buyer AND u.status='ACTIVE'
 JOIN amuniva.plus_payments p ON p.order_id=o.id AND p.review IS NULL
 WHERE e.event_id=ev AND o.id=ref AND e.event_type=kind AND e.aggregate_type='plus_order'
 AND e.claimed_until>statement_timestamp() AND e.available_at<=statement_timestamp()
 AND NOT EXISTS (SELECT FROM amuniva.plus_refunds WHERE transaction_id=p.transaction_id)
 AND (kind='plus.receipt' OR (
    NOT EXISTS (SELECT FROM amuniva.plus_periods later WHERE later.buyer=o.buyer AND later.ends_at>p.ends_at)
    AND statement_timestamp()<p.ends_at+CASE kind WHEN 'plus.week' THEN interval '-144 hours'
      WHEN 'plus.day' THEN interval '0 hours' WHEN 'plus.expiry' THEN interval '24 hours' END))
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION amuniva.plus_due(production boolean)
RETURNS TABLE(ref uuid,link bigint,active boolean) LANGUAGE sql SECURITY DEFINER
SET search_path=pg_catalog,pg_temp AS $$
 WITH due AS (
   SELECT id FROM amuniva.plus_orders WHERE buyer IS NOT NULL AND live=production
    AND next_check<=statement_timestamp() AND expires_at>statement_timestamp()-interval '7 days'
   ORDER BY next_check LIMIT 10 FOR UPDATE SKIP LOCKED
 )
 UPDATE amuniva.plus_orders o SET checks=checks+1,
    next_check=CASE WHEN statement_timestamp()+interval '5 minutes'*(1<<least(checks,6))<expires_at+interval '7 days'
        THEN statement_timestamp()+interval '5 minutes'*(1<<least(checks,6)) END,
    status=CASE WHEN status='PENDING' AND expires_at<=statement_timestamp() THEN 'EXPIRED' ELSE status END,
    link_url=CASE WHEN expires_at>statement_timestamp() THEN link_url END
 FROM due WHERE o.id=due.id RETURNING o.id,o.link_id,o.status='PENDING'
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION amuniva.plus_erase() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER
SET search_path=pg_catalog,pg_temp AS $$
BEGIN
    DELETE FROM amuniva.outbox_events e USING amuniva.plus_orders o
      WHERE o.buyer=NEW.id AND e.aggregate_type='plus_order' AND e.aggregate_public_id=o.id;
    DELETE FROM amuniva.plus_orders o WHERE buyer=NEW.id AND NOT EXISTS
      (SELECT FROM amuniva.plus_payments p WHERE p.order_id=o.id);
    UPDATE amuniva.plus_orders SET buyer=NULL,link_url=NULL,link_id=NULL WHERE buyer=NEW.id;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER plus_erasure AFTER UPDATE OF purged_at ON amuniva.users
 FOR EACH ROW WHEN (OLD.purged_at IS NULL AND NEW.purged_at IS NOT NULL) EXECUTE FUNCTION amuniva.plus_erase();

REVOKE ALL ON FUNCTION amuniva.plus_erase(),amuniva.plus_due(boolean),amuniva.plus_notice(uuid,uuid,text),
 amuniva.plus_enqueue(uuid),amuniva.plus_link(uuid,bigint,text,boolean),
 amuniva.plus_confirm(uuid,uuid,bigint,boolean,boolean,boolean,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.plus_due(boolean),amuniva.plus_notice(uuid,uuid,text) TO app_worker;
GRANT EXECUTE ON FUNCTION amuniva.plus_enqueue(uuid) TO app_runtime;
GRANT EXECUTE ON FUNCTION amuniva.plus_link(uuid,bigint,text,boolean),
 amuniva.plus_confirm(uuid,uuid,bigint,boolean,boolean,boolean,uuid) TO app_runtime,app_worker;

-- +goose Down
SET LOCAL lock_timeout = '5s';
LOCK TABLE amuniva.plus_orders,amuniva.plus_payments,amuniva.outbox_events IN ACCESS EXCLUSIVE MODE;
-- +goose StatementBegin
DO $$ BEGIN
 IF EXISTS(SELECT FROM amuniva.plus_orders) OR EXISTS(SELECT FROM amuniva.outbox_events WHERE event_type LIKE 'plus.%')
 THEN RAISE EXCEPTION 'plus order or delivery history exists'; END IF;
END $$;
-- +goose StatementEnd
DROP TRIGGER plus_erasure ON amuniva.users;
DROP FUNCTION amuniva.plus_erase(),amuniva.plus_due(boolean),amuniva.plus_notice(uuid,uuid,text),
 amuniva.plus_enqueue(uuid),amuniva.plus_link(uuid,bigint,text,boolean),
 amuniva.plus_confirm(uuid,uuid,bigint,boolean,boolean,boolean,uuid);
DROP INDEX amuniva.plus_events;
CREATE OR REPLACE VIEW amuniva.space_plans AS
SELECT s.id AS space_id, coalesce(g.plan,'FREE') AS plan, coalesce(g.version,1) AS version,
       g.id AS manual_grant_id, g.expires_at AS manual_expires_at
FROM amuniva.spaces s LEFT JOIN amuniva.plan_grants g
  ON g.space_id=s.id AND g.revoked_at IS NULL AND NOT g.expired
 AND g.starts_at<=statement_timestamp() AND (g.expires_at IS NULL OR g.expires_at>statement_timestamp());
DROP VIEW amuniva.plus_periods;
DROP TABLE amuniva.plus_refunds,amuniva.plus_payments,amuniva.plus_orders;
