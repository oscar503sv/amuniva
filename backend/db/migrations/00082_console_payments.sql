-- +goose Up
SET LOCAL lock_timeout = '5s';

ALTER TABLE amuniva.plus_refunds ADD COLUMN note text
 CHECK (char_length(note) BETWEEN 1 AND 1000 AND btrim(note)<>'' AND note !~ '[[:cntrl:]@]'),
 ADD COLUMN actor_id uuid;
CREATE INDEX plus_chronology ON amuniva.plus_payments(recorded_at DESC,id DESC);

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.plus_erase() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER
SET search_path=pg_catalog,pg_temp AS $$
BEGIN
    -- A detached order may also have duplicate approvals in review.
    IF TG_TABLE_NAME='plus_orders' THEN
        UPDATE amuniva.plus_refunds r SET note=NULL FROM amuniva.plus_payments p
        WHERE r.payment_id=p.id AND p.order_id=NEW.id AND r.note IS NOT NULL;
        RETURN NEW;
    END IF;
    DELETE FROM amuniva.outbox_events e USING amuniva.plus_orders o
      WHERE o.buyer=NEW.id AND e.aggregate_type='plus_order' AND e.aggregate_public_id=o.id;
    DELETE FROM amuniva.plus_orders o WHERE buyer=NEW.id AND retry_create AND link_id IS NULL
      AND NOT EXISTS(SELECT FROM amuniva.plus_payments p WHERE p.order_id=o.id);
    UPDATE amuniva.plus_orders SET buyer=NULL,link_url=NULL,next_check=statement_timestamp(),
      erase_after=statement_timestamp()+interval '90 days' WHERE buyer=NEW.id;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER plus_detach AFTER UPDATE OF buyer ON amuniva.plus_orders
 FOR EACH ROW WHEN (OLD.buyer IS NOT NULL AND OLD.buyer IS DISTINCT FROM NEW.buyer) EXECUTE FUNCTION amuniva.plus_erase();

-- Keep the pseudonymous actor only for the lifetime of its audit event.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.purge_console_data() RETURNS bigint
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
    WITH events AS (
        DELETE FROM amuniva.console_events WHERE id IN (
            SELECT id FROM amuniva.console_events WHERE occurred_at < now()-interval '365 days'
            ORDER BY occurred_at LIMIT 1000 FOR UPDATE SKIP LOCKED) RETURNING target_id,action,success
    ), actors AS (
        UPDATE amuniva.plus_refunds r SET actor_id=NULL FROM events e
        WHERE e.action='PAYMENT_REFUND' AND e.success AND r.payment_id=e.target_id
    ), challenges AS (
        DELETE FROM amuniva.console_challenges WHERE token_hash IN (
            SELECT token_hash FROM amuniva.console_challenges WHERE expires_at <= statement_timestamp()
            ORDER BY expires_at LIMIT 1000 FOR UPDATE SKIP LOCKED) RETURNING 1
    )
    SELECT (SELECT count(*) FROM events)+(SELECT count(*) FROM challenges)
$$;
-- +goose StatementEnd

-- NULL: no decision recorded (including legacy acknowledgements).
-- TRUE: definitely skipped for a renewal. FALSE: potentially delivered.
ALTER TABLE amuniva.outbox_events ADD COLUMN plus_skipped boolean;
UPDATE amuniva.outbox_events SET plus_skipped=false
 WHERE event_type IN ('plus.week','plus.day','plus.expiry') AND processed_at IS NULL
 AND (claim_token IS NOT NULL OR attempts>0);

-- +goose StatementBegin
CREATE FUNCTION amuniva.plus_request_late(motive text,paid timestamptz,instant timestamptz)
RETURNS boolean LANGUAGE sql IMMUTABLE STRICT SET search_path=pg_catalog,pg_temp AS $$
 SELECT motive='REQUEST' AND paid<instant-interval '168 hours'
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.plus_request_late(text,timestamptz,timestamptz) FROM PUBLIC;

-- Only the refund facade can append. No link back to the buyer survives erasure.
CREATE TABLE amuniva.plus_adjustments (
    payment_id uuid NOT NULL REFERENCES amuniva.plus_payments(id),
    refund_id uuid NOT NULL REFERENCES amuniva.plus_refunds(payment_id),
    revision bigint GENERATED ALWAYS AS IDENTITY,
    starts_at timestamptz NOT NULL,
    ends_at timestamptz NOT NULL,
    PRIMARY KEY(payment_id,revision),
    UNIQUE(refund_id,payment_id),
    CHECK(payment_id<>refund_id AND ends_at>starts_at)
);

CREATE VIEW amuniva.plus_effective AS
 SELECT p.id,p.order_id,p.recorded_at,p.amount_minor,p.currency,p.review,
        coalesce(a.starts_at,p.starts_at) AS starts_at,coalesce(a.ends_at,p.ends_at) AS ends_at
 FROM amuniva.plus_payments p
 LEFT JOIN LATERAL (
    SELECT starts_at,ends_at FROM amuniva.plus_adjustments
    WHERE payment_id=p.id ORDER BY revision DESC LIMIT 1
 ) a ON true;
GRANT SELECT ON amuniva.plus_effective TO app_runtime;

CREATE OR REPLACE VIEW amuniva.plus_periods AS
SELECT o.buyer,p.starts_at,p.ends_at FROM amuniva.plus_orders o
JOIN amuniva.plus_effective p ON p.order_id=o.id AND p.review IS NULL
WHERE o.buyer IS NOT NULL AND NOT EXISTS
 (SELECT FROM amuniva.plus_refunds r WHERE r.payment_id=p.id);

ALTER TABLE amuniva.console_events DROP CONSTRAINT console_events_action_check,
    ADD CONSTRAINT console_payment_actor CHECK (action NOT LIKE 'PAYMENT_%' OR actor_id IS NOT NULL),
    ADD CONSTRAINT console_events_action_check CHECK (action IN (
        'BOOTSTRAP','OWNER_GRANTED','OWNER_REMOVED','LOGIN','ENROLL','RECOVERY','LOGOUT','ASSIGN','REVOKE','DEACTIVATE',
        'USER_SEARCH','HOUSEHOLD_SEARCH','SUSPEND','REACTIVATE','REVOKE_SESSIONS','RESEND_VERIFICATION',
        'TICKET_CREATE','TICKET_STATUS','TICKET_ASSIGN','TICKET_NOTE',
        'USER_PLUS_GRANT','USER_PLUS_REVOKE','HOUSEHOLD_PLUS_GRANT','HOUSEHOLD_PLUS_REVOKE',
        'SELF_USER_PLUS_GRANT','SELF_USER_PLUS_REVOKE','SELF_HOUSEHOLD_PLUS_GRANT','SELF_HOUSEHOLD_PLUS_REVOKE',
        'BETA_LIST','BETA_CREATE','BETA_RESEND','BETA_CANCEL','PAYMENT_LIST','PAYMENT_VIEW','PAYMENT_REFUND'));
CREATE INDEX console_payment_quota ON amuniva.console_events(actor_id,occurred_at DESC) WHERE action LIKE 'PAYMENT_%';

-- Shared by the preview and the write. A future gap starts at the original
-- boundary, an active gap starts now. Never restart an already used period.
-- +goose StatementBegin
CREATE FUNCTION amuniva.plus_refund_plan(target uuid, instant timestamptz)
RETURNS TABLE(version text, paid_until timestamptz, grace_until timestamptz, gift boolean,
 gift_until timestamptz, account text, shifts jsonb, last_order uuid)
LANGUAGE sql STABLE STRICT SET search_path=pg_catalog,pg_temp AS $$
 WITH RECURSIVE source AS (
    SELECT o.buyer,o.term,p.recorded_at,p.amount_minor,p.currency,p.review,p.starts_at,p.ends_at,u.status,g.id AS grant_id,g.expires_at
    FROM amuniva.plus_effective p JOIN amuniva.plus_orders o ON o.id=p.order_id
    LEFT JOIN amuniva.users u ON u.id=o.buyer
    LEFT JOIN amuniva.spaces s ON s.personal_owner_user_id=u.id AND s.kind='PERSONAL'
    LEFT JOIN amuniva.plan_grants g ON g.space_id=s.id AND g.revoked_at IS NULL AND NOT g.expired
       AND g.starts_at<=instant AND (g.expires_at IS NULL OR g.expires_at>instant)
    WHERE p.id=target
 ), remaining AS (
    SELECT p.id,p.order_id,p.starts_at,p.ends_at,
           CASE o.term WHEN 'MONTH' THEN interval '1 month' ELSE interval '12 months' END AS duration
    FROM source s JOIN amuniva.plus_orders o ON o.buyer=s.buyer
    JOIN amuniva.plus_effective p ON p.order_id=o.id AND p.review IS NULL
    WHERE p.id<>target AND p.ends_at>instant-interval '72 hours'
      AND NOT EXISTS(SELECT FROM amuniva.plus_refunds r WHERE r.payment_id=p.id)
 ), chain AS (
    SELECT p.id,p.order_id,p.ends_at AS old_end,greatest(s.starts_at,instant) AS first_at,
      ((greatest(s.starts_at,instant) AT TIME ZONE 'UTC')+p.duration) AT TIME ZONE 'UTC' AS last_at
    FROM source s JOIN remaining p ON p.starts_at=s.ends_at WHERE s.ends_at>instant
    UNION ALL
    SELECT p.id,p.order_id,p.ends_at,c.last_at,((c.last_at AT TIME ZONE 'UTC')+p.duration) AT TIME ZONE 'UTC'
    FROM chain c JOIN remaining p ON p.starts_at=c.old_end
 ), result AS (
    SELECT max(coalesce(c.last_at,p.ends_at)) AS deadline,
      (array_agg(p.order_id ORDER BY coalesce(c.last_at,p.ends_at) DESC))[1] AS final_order,
      jsonb_agg(jsonb_build_array(p.id,p.starts_at,p.ends_at,p.duration) ORDER BY p.id) AS snapshot,
      coalesce(jsonb_agg(jsonb_build_object('id',c.id,'ref',c.order_id,'start',c.first_at,'finish',c.last_at)
         ORDER BY c.first_at) FILTER(WHERE c.id IS NOT NULL),'[]') AS moves
    FROM remaining p LEFT JOIN chain c ON c.id=p.id
 )
 SELECT encode(sha256(convert_to(jsonb_build_array(target,s, snapshot, s.starts_at>instant,s.ends_at>instant,
        (instant AT TIME ZONE 'UTC')::date)::text,'UTF8')),'hex'),
        deadline,deadline+interval '72 hours',s.grant_id IS NOT NULL,s.expires_at,s.status,moves,final_order
 FROM source s CROSS JOIN result
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION amuniva.console_payments(token bytea,target uuid,customer uuid,external_id text,
 state text,production boolean,since_at timestamptz,before_at timestamptz,cursor_id uuid)
RETURNS TABLE(id uuid,recorded timestamptz,term text,live boolean,status text,starts timestamptz,ends timestamptz,
 refunded timestamptz,buyer uuid,review text,external_ref text,cents bigint,reason text,note text,
 late boolean,version text,paid_until timestamptz,grace_until timestamptz,gift boolean,gift_until timestamptz,
 account text,moved integer,next_start timestamptz)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
 WITH staff AS (
    SELECT r.role,r.user_id FROM amuniva.console_roles r JOIN amuniva.user_sessions s ON s.user_id=r.user_id
    JOIN amuniva.users u ON u.id=r.user_id AND u.status='ACTIVE'
    WHERE s.token_hash=token AND s.kind='CONSOLE' AND s.mfa_verified_at IS NOT NULL AND s.revoked_at IS NULL
      AND least(s.absolute_expires_at,s.idle_expires_at)>statement_timestamp()
      AND r.role IN ('Owner','Admin','Billing','Support')
      AND (external_id IS NULL OR r.role<>'Support')
 ), page AS MATERIALIZED (
    SELECT p.id,p.recorded_at,o.term,p.live,p.review,p.transaction_id,p.amount_minor,o.buyer,
           r.refunded_at,r.reason,r.note,st.role,st.user_id,
           CASE WHEN r.payment_id IS NOT NULL THEN 'REFUNDED' WHEN p.review IS NULL THEN 'PAID' ELSE 'REVIEW' END AS state_name
    FROM staff st CROSS JOIN amuniva.plus_payments p JOIN amuniva.plus_orders o ON o.id=p.order_id
    LEFT JOIN amuniva.plus_refunds r ON r.payment_id=p.id
    WHERE (target IS NULL OR p.id=target) AND (customer IS NULL OR o.buyer=customer)
      AND (external_id IS NULL OR (p.provider='WOMPI' AND p.transaction_id=external_id))
      AND (production IS NULL OR p.live=production)
      AND (since_at IS NULL OR p.recorded_at>=since_at) AND (before_at IS NULL OR p.recorded_at<before_at)
      AND (cursor_id IS NULL OR (p.recorded_at,p.id)<(SELECT c.recorded_at,c.id FROM amuniva.plus_payments c WHERE c.id=cursor_id))
      AND (state IS NULL OR CASE WHEN r.payment_id IS NOT NULL THEN 'REFUNDED' WHEN p.review IS NULL THEN 'PAID' ELSE 'REVIEW' END=state)
    ORDER BY p.recorded_at DESC,p.id DESC LIMIT 51
 )
 SELECT q.id,q.recorded_at,q.term,q.live,q.state_name,e.starts_at,e.ends_at,q.refunded_at,
    CASE WHEN target IS NOT NULL THEN q.buyer END,q.review,
    CASE WHEN q.role<>'Support' THEN q.transaction_id END,CASE WHEN q.role<>'Support' THEN q.amount_minor END,
    CASE WHEN target IS NOT NULL AND q.role<>'Support' THEN q.reason END,
    CASE WHEN target IS NOT NULL AND q.role<>'Support' AND q.buyer IS NOT NULL THEN q.note END,
    amuniva.plus_request_late('REQUEST',q.recorded_at,statement_timestamp()),v.version,v.paid_until,v.grace_until,v.gift,v.gift_until,
    v.account,jsonb_array_length(v.shifts),(v.shifts->0->>'start')::timestamptz
 FROM page q JOIN amuniva.plus_effective e ON e.id=q.id
 LEFT JOIN LATERAL amuniva.plus_refund_plan(
   CASE WHEN q.refunded_at IS NULL AND q.role<>'Support'
     AND (q.buyer IS DISTINCT FROM q.user_id OR q.role='Owner') THEN target END,
   statement_timestamp()) v ON true
 ORDER BY q.recorded_at DESC,q.id DESC
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION amuniva.console_refund(token bytea,target uuid,motive text,memo text,confirmation text,expected text)
RETURNS text LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
 actor uuid;
 customer uuid;
 staff text;
 personal uuid;
 payment amuniva.plus_payments;
 prior amuniva.plus_refunds;
 instant timestamptz;
 plan record;
 item record;
 result text;
BEGIN
 SELECT user_id INTO actor FROM amuniva.user_sessions WHERE token_hash=token AND kind='CONSOLE';
 IF NOT FOUND THEN RETURN 'denied'; END IF;
 SELECT o.buyer INTO customer FROM amuniva.plus_orders o JOIN amuniva.plus_payments p ON p.order_id=o.id WHERE p.id=target;
 -- Same UUID order as role changes. Re-read session, purchase and buyer after waiting.
 PERFORM FROM amuniva.users WHERE id IN (actor,customer) ORDER BY id FOR NO KEY UPDATE;
 SELECT r.role INTO staff FROM amuniva.console_roles r JOIN amuniva.user_sessions s ON s.user_id=r.user_id
 JOIN amuniva.users u ON u.id=r.user_id AND u.status='ACTIVE'
 WHERE s.user_id=actor AND s.token_hash=token AND s.kind='CONSOLE' AND s.mfa_verified_at IS NOT NULL
   AND s.revoked_at IS NULL AND least(s.absolute_expires_at,s.idle_expires_at)>clock_timestamp()
 FOR NO KEY UPDATE OF s;
 IF NOT FOUND OR staff NOT IN ('Owner','Admin','Billing') THEN RETURN 'denied'; END IF;
 SELECT id INTO personal FROM amuniva.spaces WHERE personal_owner_user_id=customer AND kind='PERSONAL';
 PERFORM pg_advisory_xact_lock(hashtextextended('personal-plan:'||personal::text,0));
 SELECT * INTO payment FROM amuniva.plus_payments WHERE id=target FOR UPDATE;
 IF NOT FOUND THEN
    result:='missing';
 ELSE
    SELECT buyer INTO customer FROM amuniva.plus_orders WHERE id=payment.order_id FOR UPDATE;
    SELECT * INTO prior FROM amuniva.plus_refunds WHERE payment_id=target;
    instant:=clock_timestamp();
    IF customer=actor AND staff<>'Owner' THEN
        result:='denied';
    ELSIF (customer IS NULL AND memo IS NOT NULL) OR confirmation IS NULL OR confirmation NOT IN ('WOMPI_REFUNDED','WOMPI_REFUNDED_LATE')
      OR motive IS NULL OR motive NOT IN ('REQUEST','DUPLICATE','ERROR') THEN
        result:='invalid';
    ELSIF prior.payment_id IS NOT NULL THEN
        IF prior.actor_id=actor AND prior.reason=motive AND prior.note IS NOT DISTINCT FROM memo THEN
            RETURN 'ok';
        END IF;
        result:='conflict';
    ELSIF amuniva.plus_request_late(motive,payment.recorded_at,instant) AND confirmation<>'WOMPI_REFUNDED_LATE' THEN
        result:='late';
    END IF;
 END IF;

 IF result IS NULL THEN
    SELECT * INTO plan FROM amuniva.plus_refund_plan(target,instant);
    IF plan.version IS DISTINCT FROM expected OR expected IS NULL THEN
        result:='conflict';
    END IF;
 END IF;
 -- Lock before checking the lease. An in-flight delivery must finish before
 -- its event can be retired. Claims use SKIP LOCKED. A duplicate approval
 -- shares the order but must leave the approved purchase's deliveries alone.
 IF result IS NULL AND payment.review IS NULL THEN
    FOR item IN
        SELECT e.claimed_until FROM amuniva.outbox_events e
        WHERE e.aggregate_type='plus_order' AND e.processed_at IS NULL
          AND (e.aggregate_public_id=payment.order_id
            OR (e.aggregate_public_id=plan.last_order AND e.event_type IN ('plus.week','plus.day','plus.expiry'))
            OR e.aggregate_public_id IN
              (SELECT ref FROM jsonb_to_recordset(plan.shifts) AS x(ref uuid)))
        ORDER BY e.id FOR UPDATE
    LOOP
        IF item.claimed_until>clock_timestamp() THEN
            result:='conflict';
            EXIT;
        END IF;
    END LOOP;
 END IF;
 IF result IS NULL THEN
    INSERT INTO amuniva.plus_refunds(payment_id,refunded_at,reason,note,actor_id)
        VALUES(target,instant,motive,memo,actor);
    IF payment.review IS NULL THEN
        DELETE FROM amuniva.outbox_events WHERE aggregate_type='plus_order'
            AND aggregate_public_id=payment.order_id AND processed_at IS NULL;
    END IF;
    FOR item IN SELECT * FROM jsonb_to_recordset(plan.shifts) AS x(id uuid,ref uuid,"start" timestamptz,finish timestamptz) LOOP
        INSERT INTO amuniva.plus_adjustments(payment_id,refund_id,starts_at,ends_at)
            VALUES(item.id,target,item.start,item.finish);
        -- Reschedule pending and skipped reminders even on intermediate
        -- periods. They may become final after another refund. Never recreate
        -- receipts, completed deliveries or events removed by retention.
        WITH pending AS (
            DELETE FROM amuniva.outbox_events WHERE aggregate_type='plus_order' AND aggregate_public_id=item.ref
              AND event_type IN ('plus.week','plus.day','plus.expiry')
              AND (processed_at IS NULL OR plus_skipped)
            RETURNING event_type
        )
        INSERT INTO amuniva.outbox_events(event_type,aggregate_type,aggregate_public_id,payload,available_at,plus_scheduled_at)
            SELECT kind,'plus_order',item.ref,'{}',due,due FROM (VALUES
                ('plus.week',item.finish-interval '168 hours'),('plus.day',item.finish-interval '24 hours'),
                ('plus.expiry',item.finish)) AS dates(kind,due) JOIN pending ON event_type=kind;
    END LOOP;
    -- Removing a renewal can make its predecessor the last period again.
    -- A skipped event never reached the mailer, so keep its idempotency key.
    IF payment.review IS NULL THEN
        UPDATE amuniva.outbox_events SET processed_at=NULL,available_at=plus_scheduled_at,plus_skipped=NULL
        WHERE aggregate_type='plus_order' AND aggregate_public_id=plan.last_order
          AND event_type IN ('plus.week','plus.day','plus.expiry') AND plus_skipped AND processed_at IS NOT NULL
          AND plus_scheduled_at+interval '24 hours'>instant;
    END IF;
    result:='ok';
 END IF;
 INSERT INTO amuniva.console_events(actor_id,target_id,action,success) VALUES(actor,target,'PAYMENT_REFUND',result='ok');
 RETURN result;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION amuniva.plus_refund_plan(uuid,timestamptz),
 amuniva.console_payments(bytea,uuid,uuid,text,text,boolean,timestamptz,timestamptz,uuid),
 amuniva.console_refund(bytea,uuid,text,text,text,text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION amuniva.console_payments(bytea,uuid,uuid,text,text,boolean,timestamptz,timestamptz,uuid),
 amuniva.console_refund(bytea,uuid,text,text,text,text) TO app_runtime;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.plus_notice(ev uuid,ref uuid,kind text)
RETURNS TABLE(recipient text,locale text,deadline timestamp) LANGUAGE sql SECURITY DEFINER
SET search_path=pg_catalog,pg_temp AS $$
 WITH candidate AS MATERIALIZED (
    SELECT e.id,u.email::text AS address,u.preferred_locale,p.ends_at AT TIME ZONE u.time_zone AS local_end,
        kind<>'plus.receipt' AND EXISTS (
            SELECT FROM amuniva.plus_periods later WHERE later.buyer=o.buyer AND later.ends_at>p.ends_at
        ) AS superseded
    FROM amuniva.outbox_events e
    JOIN amuniva.plus_orders o ON o.id=e.aggregate_public_id
    JOIN amuniva.users u ON u.id=o.buyer AND u.status='ACTIVE'
    JOIN amuniva.plus_effective p ON p.order_id=o.id AND p.review IS NULL
    WHERE e.event_id=ev AND o.id=ref AND e.event_type=kind AND e.aggregate_type='plus_order'
    AND e.claimed_until>statement_timestamp() AND e.available_at<=statement_timestamp()
    AND NOT EXISTS (SELECT FROM amuniva.plus_refunds WHERE payment_id=p.id)
    AND (kind='plus.receipt' OR (
       statement_timestamp()>=p.ends_at-CASE kind WHEN 'plus.week' THEN interval '168 hours'
         WHEN 'plus.day' THEN interval '24 hours' WHEN 'plus.expiry' THEN interval '0 hours' END AND
       statement_timestamp()<p.ends_at+CASE kind WHEN 'plus.week' THEN interval '-144 hours'
         WHEN 'plus.day' THEN interval '0 hours' WHEN 'plus.expiry' THEN interval '24 hours' END))
 ), marked AS (
    -- Once offered to the transport, even a lost acknowledgement is ambiguous.
    UPDATE amuniva.outbox_events e SET plus_skipped=c.superseded AND e.plus_skipped IS NOT FALSE
    FROM candidate c WHERE e.id=c.id
    RETURNING c.*
 )
 SELECT address,preferred_locale,local_end FROM marked WHERE NOT superseded
$$;
-- +goose StatementEnd

-- +goose Down
SET LOCAL lock_timeout = '5s';
LOCK TABLE amuniva.plus_refunds,amuniva.plus_adjustments,amuniva.console_events,amuniva.outbox_events IN ACCESS EXCLUSIVE MODE;
-- +goose StatementBegin
DO $$ BEGIN
 IF EXISTS(SELECT FROM amuniva.plus_refunds) OR EXISTS(SELECT FROM amuniva.plus_adjustments)
   OR EXISTS(SELECT FROM amuniva.console_events WHERE action LIKE 'PAYMENT_%')
   OR EXISTS(SELECT FROM amuniva.outbox_events WHERE plus_skipped) THEN
    RAISE EXCEPTION 'payment operations history exists';
 END IF;
END $$;
-- +goose StatementEnd
DROP FUNCTION amuniva.console_payments(bytea,uuid,uuid,text,text,boolean,timestamptz,timestamptz,uuid),
 amuniva.console_refund(bytea,uuid,text,text,text,text),amuniva.plus_refund_plan(uuid,timestamptz);
DROP FUNCTION amuniva.plus_request_late(text,timestamptz,timestamptz);
DROP TRIGGER plus_detach ON amuniva.plus_orders;
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.plus_erase() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER
SET search_path=pg_catalog,pg_temp AS $$
BEGIN
    DELETE FROM amuniva.outbox_events e USING amuniva.plus_orders o
      WHERE o.buyer=NEW.id AND e.aggregate_type='plus_order' AND e.aggregate_public_id=o.id;
    DELETE FROM amuniva.plus_orders o WHERE buyer=NEW.id AND retry_create AND link_id IS NULL
      AND NOT EXISTS(SELECT FROM amuniva.plus_payments p WHERE p.order_id=o.id);
    UPDATE amuniva.plus_orders SET buyer=NULL,link_url=NULL,next_check=statement_timestamp(),
      erase_after=statement_timestamp()+interval '90 days' WHERE buyer=NEW.id;
    RETURN NEW;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.purge_console_data() RETURNS bigint
LANGUAGE sql SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
    WITH events AS (
        DELETE FROM amuniva.console_events WHERE id IN (
            SELECT id FROM amuniva.console_events WHERE occurred_at < now()-interval '365 days'
            ORDER BY occurred_at LIMIT 1000 FOR UPDATE SKIP LOCKED) RETURNING 1
    ), challenges AS (
        DELETE FROM amuniva.console_challenges WHERE token_hash IN (
            SELECT token_hash FROM amuniva.console_challenges WHERE expires_at <= statement_timestamp()
            ORDER BY expires_at LIMIT 1000 FOR UPDATE SKIP LOCKED) RETURNING 1
    )
    SELECT (SELECT count(*) FROM events)+(SELECT count(*) FROM challenges)
$$;
-- +goose StatementEnd
DROP INDEX amuniva.console_payment_quota;
ALTER TABLE amuniva.console_events DROP CONSTRAINT console_events_action_check,
    DROP CONSTRAINT console_payment_actor,
    ADD CONSTRAINT console_events_action_check CHECK (action IN (
        'BOOTSTRAP','OWNER_GRANTED','OWNER_REMOVED','LOGIN','ENROLL','RECOVERY','LOGOUT','ASSIGN','REVOKE','DEACTIVATE',
        'USER_SEARCH','HOUSEHOLD_SEARCH','SUSPEND','REACTIVATE','REVOKE_SESSIONS','RESEND_VERIFICATION',
        'TICKET_CREATE','TICKET_STATUS','TICKET_ASSIGN','TICKET_NOTE',
        'USER_PLUS_GRANT','USER_PLUS_REVOKE','HOUSEHOLD_PLUS_GRANT','HOUSEHOLD_PLUS_REVOKE',
        'SELF_USER_PLUS_GRANT','SELF_USER_PLUS_REVOKE','SELF_HOUSEHOLD_PLUS_GRANT','SELF_HOUSEHOLD_PLUS_REVOKE',
        'BETA_LIST','BETA_CREATE','BETA_RESEND','BETA_CANCEL'));
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION amuniva.plus_notice(ev uuid,ref uuid,kind text)
RETURNS TABLE(recipient text,locale text,deadline timestamp) LANGUAGE sql SECURITY DEFINER
SET search_path=pg_catalog,pg_temp AS $$
 SELECT u.email::text,u.preferred_locale,p.ends_at AT TIME ZONE u.time_zone FROM amuniva.outbox_events e
 JOIN amuniva.plus_orders o ON o.id=e.aggregate_public_id
 JOIN amuniva.users u ON u.id=o.buyer AND u.status='ACTIVE'
 JOIN amuniva.plus_payments p ON p.order_id=o.id AND p.review IS NULL
 WHERE e.event_id=ev AND o.id=ref AND e.event_type=kind AND e.aggregate_type='plus_order'
 AND e.claimed_until>statement_timestamp() AND e.available_at<=statement_timestamp()
 AND NOT EXISTS (SELECT FROM amuniva.plus_refunds WHERE payment_id=p.id)
 AND (kind='plus.receipt' OR (
    NOT EXISTS (SELECT FROM amuniva.plus_periods later WHERE later.buyer=o.buyer AND later.ends_at>p.ends_at)
    AND statement_timestamp()<p.ends_at+CASE kind WHEN 'plus.week' THEN interval '-144 hours'
      WHEN 'plus.day' THEN interval '0 hours' WHEN 'plus.expiry' THEN interval '24 hours' END))
$$;
-- +goose StatementEnd

CREATE OR REPLACE VIEW amuniva.plus_periods AS
SELECT o.buyer,p.starts_at,p.ends_at FROM amuniva.plus_orders o
JOIN amuniva.plus_payments p ON p.order_id=o.id AND p.review IS NULL
WHERE o.buyer IS NOT NULL AND NOT EXISTS
 (SELECT FROM amuniva.plus_refunds r WHERE r.payment_id=p.id);

ALTER TABLE amuniva.outbox_events DROP COLUMN plus_skipped;
DROP VIEW amuniva.plus_effective;
DROP TABLE amuniva.plus_adjustments;
DROP INDEX amuniva.plus_chronology;
ALTER TABLE amuniva.plus_refunds DROP COLUMN note,DROP COLUMN actor_id;
