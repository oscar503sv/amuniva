import { Button, Card, EmptyState } from "@amuniva/ui";
import { Link } from "@tanstack/react-router";
import { useEffect, useRef, useState } from "react";
import { PageHeader } from "../../layout/page-header";
import { useI18n } from "../../lib/i18n";
import { useMoneyFormat } from "../../lib/privacy";
import { useHouseholdMembers } from "../../lib/queries/household-members";
import { useHouseholdSpace } from "../../lib/queries/spaces";
import { QueryState } from "../finance";
import { useAnchorHeading } from "../household/anchor-heading";
import { formatCivilDate } from "../../lib/obligation-dates";
import { Contributions } from "../shared-expenses/contributions";
import { HouseholdScope } from "../shared-expenses/household-scope";
import type { HouseholdContext } from "../shared-expenses/household-scope";
import { PaymentDialog, disputeLabels, paymentLabels } from "./payment-dialog";
import type { PaymentAction } from "./payment-dialog";
import {
  useHouseholdBalances,
  useHouseholdPayments,
  usePersonalBalances,
  useSettlementIdentity,
} from "./queries";
import type { Payment, Position } from "./queries";
import "../shared-expenses/shared-expenses.css";

type Pair = {
  householdId: string;
  id: string;
  name: string;
  position?: Position;
  payments: Payment[];
};

function activePayment(payment: Payment) {
  return (
    payment.status === "PENDING_CONFIRMATION" || payment.status === "DISPUTED"
  );
}

function otherParty(payment: Payment, selfId: string) {
  return payment.creditorId === selfId ? payment.debtorId : payment.creditorId;
}

function PairList({
  pairs,
  selfId,
  timeZone,
  personal,
  title,
}: {
  pairs: Pair[];
  selfId: string;
  timeZone: string;
  personal: boolean;
  title: string;
}) {
  const { t, locale } = useI18n();
  const { moneyText } = useMoneyFormat();
  const [dialog, setDialog] = useState<{
    householdId: string;
    counterpartyId: string;
    action: { kind: "REGISTER" } | { kind: RowAction; paymentId: string };
  }>();
  const currentPair = pairs.find(
    ({ householdId, id }) =>
      householdId === dialog?.householdId && id === dialog.counterpartyId,
  );
  const paymentId =
    dialog?.action.kind !== "REGISTER" ? dialog?.action.paymentId : undefined;
  const currentPayment = currentPair?.payments.find(
    ({ id }) => id === paymentId,
  );
  const heading = useAnchorHeading(
    personal && pairs.length ? "former-balances" : undefined,
  );
  const restoreFocus = useRef(false);
  useEffect(() => {
    if (dialog || !restoreFocus.current) return;
    restoreFocus.current = false;
    heading.current?.focus();
  }, [dialog, heading]);

  return (
    <>
      {(!personal || pairs.length > 0) && (
        <section
          className={
            personal ? "shared-section former-balances" : "shared-section"
          }
          id={personal ? "former-balances" : undefined}
        >
          <h2 ref={heading} tabIndex={-1}>
            {title}
          </h2>
          {pairs.length === 0 ? (
            <EmptyState icon="check" title={t.balanceEmpty} />
          ) : (
            <ul className="shared-list">
              {pairs.map((pair) => {
                const net = BigInt(pair.position?.netMinor ?? "0");
                const amount = moneyText(
                  (net < 0n ? -net : net).toString(),
                  locale,
                );
                const open = pair.payments.filter(activePayment);
                const canRegister =
                  pair.position?.canRegisterReimbursement ?? false;
                const limitReached =
                  !canRegister &&
                  net < 0n &&
                  (pair.position?.openReimbursementCount ?? 0) >= 10;
                const limitId = `payment-limit-${pair.householdId}-${pair.id}`;
                return (
                  <li key={`${pair.householdId}/${pair.id}`}>
                    <Card className="shared-card">
                      <header className="shared-card__header">
                        <h3>{pair.name}</h3>
                      </header>
                      <p>
                        {net === 0n
                          ? t.balanceEven
                          : (net < 0n ? t.balanceOwe : t.balanceDue)
                              .replace("{amount}", amount)
                              .replace("{name}", () => pair.name)}
                      </p>
                      {open.map((payment) => (
                        <PaymentRow
                          key={payment.id}
                          payment={payment}
                          selfId={selfId}
                          name={pair.name}
                          onAction={(kind) =>
                            setDialog({
                              householdId: pair.householdId,
                              counterpartyId: pair.id,
                              action: { kind, paymentId: payment.id },
                            })
                          }
                        />
                      ))}
                      <PaymentHistory payments={pair.payments} />
                      {(canRegister || limitReached) && (
                        <div className="shared-actions">
                          <Button
                            disabled={!canRegister}
                            aria-describedby={
                              limitReached ? limitId : undefined
                            }
                            onClick={() =>
                              setDialog({
                                householdId: pair.householdId,
                                counterpartyId: pair.id,
                                action: { kind: "REGISTER" },
                              })
                            }
                          >
                            {t.reimbursementPay}
                          </Button>
                        </div>
                      )}
                      {limitReached && (
                        <p className="shared-hint" id={limitId}>
                          {t.reimbursementOpenLimit}
                        </p>
                      )}
                    </Card>
                  </li>
                );
              })}
            </ul>
          )}
        </section>
      )}
      {dialog && (
        <PaymentDialog
          action={
            dialog.action.kind === "REGISTER"
              ? {
                  kind: "REGISTER",
                  maximum: BigInt(
                    currentPair?.position?.maxPayableMinor ?? "0",
                  ),
                }
              : { kind: dialog.action.kind, payment: currentPayment }
          }
          available={
            dialog.action.kind === "REGISTER"
              ? (currentPair?.position?.canRegisterReimbursement ?? false)
              : paymentActions(currentPayment, selfId).includes(
                  dialog.action.kind,
                )
          }
          householdId={dialog.householdId}
          counterpartyId={dialog.counterpartyId}
          counterpartyName={currentPair?.name ?? t.balanceOther}
          selfId={selfId}
          timeZone={timeZone}
          personal={personal}
          onDone={() => {
            restoreFocus.current = true;
          }}
          onClose={() => setDialog(undefined)}
        />
      )}
    </>
  );
}

function PaymentHistory({ payments }: { payments: Payment[] }) {
  const { t } = useI18n();
  const history = payments.filter((payment) => !activePayment(payment));
  if (!history.length) return null;
  return (
    <details>
      <summary>{t.reimbursementHistory}</summary>
      <ul className="shared-list">
        {history.map((payment) => (
          <li key={payment.id}>
            <PaymentStatus payment={payment} />
          </li>
        ))}
      </ul>
    </details>
  );
}

function PaymentStatus({ payment, name }: { payment: Payment; name?: string }) {
  const { t, locale } = useI18n();
  const { moneyText } = useMoneyFormat();
  const labels = {
    PENDING_CONFIRMATION: "reimbursementPending",
    DISPUTED: "reimbursementDisputed",
    CONFIRMED: "reimbursementConfirmed",
    CANCELLED: "reimbursementCancelled",
  } as const;
  const message = name ? t.reimbursementReceived : t[labels[payment.status]];
  return (
    <>
      <p>
        {message
          .replace("{amount}", moneyText(payment.amountMinor, locale))
          .replace("{name}", () => name ?? "")}
      </p>
      <time className="shared-card__meta" dateTime={payment.effectiveDate}>
        {formatCivilDate(payment.effectiveDate, locale)}
      </time>
      {payment.disputeReason && (
        <p className="shared-card__meta">
          {t.reimbursementReason} · {t[disputeLabels[payment.disputeReason]]}
        </p>
      )}
    </>
  );
}

function PaymentReadLimit({ payments }: { payments: Payment[] }) {
  const { t } = useI18n();
  const open = payments.filter(activePayment).length;
  return open >= 100 || payments.length - open >= 50 ? (
    <p className="shared-hint">{t.reimbursementReadLimit}</p>
  ) : null;
}

type RowAction = Exclude<PaymentAction["kind"], "REGISTER">;

function paymentActions(
  payment: Payment | undefined,
  selfId: string,
): RowAction[] {
  if (!payment || !activePayment(payment)) return [];
  if (payment.debtorId === selfId) return ["CANCEL"];
  if (
    payment.creditorId === selfId &&
    payment.status === "PENDING_CONFIRMATION"
  )
    return ["CONFIRM", "DISPUTE"];
  return [];
}

function PaymentRow({
  payment,
  selfId,
  name,
  onAction,
  inbox = false,
}: {
  payment: Payment;
  selfId: string;
  name: string;
  onAction: (action: RowAction) => void;
  inbox?: boolean;
}) {
  const { t } = useI18n();
  const actions = paymentActions(payment, selfId);
  return (
    <div className="shared-section">
      <PaymentStatus payment={payment} name={inbox ? name : undefined} />
      {actions.length > 0 && (
        <div className="shared-actions">
          {actions.map((action) => (
            <Button
              key={action}
              variant={action === "CONFIRM" ? "primary" : "secondary"}
              onClick={() => onAction(action)}
            >
              {t[paymentLabels[action]]}
            </Button>
          ))}
        </div>
      )}
    </div>
  );
}

export function HouseholdBalancesPage({ timeZone }: { timeZone: string }) {
  const { t } = useI18n();
  return (
    <div className="shared-page">
      <PageHeader actions={null} back="household">
        {t.balances}
      </PageHeader>
      <HouseholdScope>
        {(context) => (
          <HouseholdBalances
            key={context.spaceId}
            context={context}
            timeZone={timeZone}
          />
        )}
      </HouseholdScope>
    </div>
  );
}

function HouseholdBalances({
  context,
  timeZone,
}: {
  context: HouseholdContext;
  timeZone: string;
}) {
  const { t } = useI18n();
  const { spaceId, members, selfId } = context;
  const balances = useHouseholdBalances(spaceId);
  const payments = useHouseholdPayments(spaceId);
  const ownPayments = (payments.data ?? []).filter(
    (payment) => payment.creditorId === selfId || payment.debtorId === selfId,
  );
  const ids = new Set(
    members.filter(({ isSelf }) => !isSelf).map(({ id }) => id),
  );
  const hasFormer =
    (balances.data ?? []).some(
      ({ counterpartyId }) => !ids.has(counterpartyId),
    ) ||
    (selfId !== undefined &&
      ownPayments.some((payment) => !ids.has(otherParty(payment, selfId))));
  const pairs = selfId
    ? Array.from(ids, (id) => ({
        id,
        householdId: spaceId,
        name:
          members.find((member) => member.id === id)?.displayName ??
          t.balanceOther,
        position: balances.data?.find(
          (balance) => balance.counterpartyId === id,
        ),
        payments: ownPayments.filter(
          (payment) => otherParty(payment, selfId) === id,
        ),
      }))
    : [];
  return (
    <>
      <QueryState query={balances} layout="list" />
      <QueryState query={payments} layout="list" />
      {selfId && balances.isSuccess && payments.isSuccess && (
        <PairList
          pairs={pairs}
          selfId={selfId}
          timeZone={timeZone}
          personal={false}
          title={t.balanceActiveMembers}
        />
      )}
      {hasFormer && (
        <p>
          <Link to="/app" hash="former-balances">
            {t.balanceFormerLink}
          </Link>
        </p>
      )}
      <PaymentReadLimit payments={ownPayments} />
      <Contributions spaceId={spaceId} summary />
    </>
  );
}

export function FormerBalances({ timeZone }: { timeZone: string }) {
  const { t } = useI18n();
  const balances = usePersonalBalances();
  const household = useHouseholdSpace();
  const positions = balances.data?.balances ?? [];
  const payments = balances.data?.reimbursements ?? [];
  const currentId = household.data?.id;
  const needsMembers =
    Boolean(currentId) &&
    (positions.some(({ householdId }) => householdId === currentId) ||
      payments.some(({ householdId }) => householdId === currentId));
  const members = useHouseholdMembers(needsMembers ? currentId : undefined);
  const hasRows = positions.length > 0 || payments.length > 0;
  const identity = useSettlementIdentity(hasRows);
  const ready =
    (household.isSuccess || Boolean(household.data)) &&
    (!needsMembers || members.data !== undefined);
  const selfId = identity.data;
  const memberIds = new Set(members.data?.map(({ id }) => id));
  const isFormer = (householdId: string, id: string) =>
    household.data?.id !== householdId || !memberIds.has(id);
  const pairs = new Map<string, Pair>();
  function ensure(householdId: string, id: string, displayName: string | null) {
    const key = `${householdId}/${id}`;
    const pair: Pair = pairs.get(key) ?? {
      householdId,
      id,
      name: displayName ?? t.balanceOther,
      payments: [],
    };
    if (displayName) pair.name = displayName;
    pairs.set(key, pair);
    return pair;
  }
  if (ready && selfId) {
    for (const balance of positions) {
      if (isFormer(balance.householdId, balance.counterpartyId))
        ensure(
          balance.householdId,
          balance.counterpartyId,
          balance.displayName,
        ).position = balance;
    }
    for (const payment of payments) {
      if (payment.creditorId !== selfId && payment.debtorId !== selfId)
        continue;
      const id = otherParty(payment, selfId);
      if (isFormer(payment.householdId, id))
        ensure(payment.householdId, id, payment.displayName).payments.push(
          payment,
        );
    }
  }
  return (
    <>
      {(!balances.isSuccess || !ready || (hasRows && !selfId)) && (
        <div className="shared-section former-balances">
          <QueryState query={balances} layout="list" />
          <QueryState query={household} />
          {needsMembers && <QueryState query={members} />}
          {hasRows && <QueryState query={identity} />}
        </div>
      )}
      {balances.data && ready && selfId && (
        <PairList
          pairs={[...pairs.values()]}
          selfId={selfId}
          timeZone={timeZone}
          personal
          title={t.balanceFormer}
        />
      )}
      {ready && pairs.size > 0 && <PaymentReadLimit payments={payments} />}
    </>
  );
}

export function ReceivedPayments({ timeZone }: { timeZone: string }) {
  const { t } = useI18n();
  const balances = usePersonalBalances();
  const identity = useSettlementIdentity();
  const [dialog, setDialog] = useState<{
    kind: RowAction;
    householdId: string;
    counterpartyId: string;
    paymentId: string;
  }>();
  const currentPayment = balances.data?.reimbursements.find(
    ({ id, householdId }) =>
      id === dialog?.paymentId && householdId === dialog.householdId,
  );
  const heading = useRef<HTMLHeadingElement>(null);
  const resolved = useRef(false);
  useEffect(() => {
    if (dialog || !resolved.current) return;
    resolved.current = false;
    heading.current?.focus();
  }, [dialog]);
  const selfId = identity.data;
  const incoming = balances.data?.reimbursements.filter(
    (payment) =>
      payment.creditorId === selfId &&
      payment.status === "PENDING_CONFIRMATION",
  );
  return (
    <section className="shared-section">
      <h2 ref={heading} tabIndex={-1}>
        {t.reimbursementInbox}
      </h2>
      <QueryState query={balances} layout="list" />
      <QueryState query={identity} />
      {selfId && incoming?.length === 0 && <p>{t.reimbursementInboxEmpty}</p>}
      {selfId && (
        <ul className="shared-list">
          {incoming?.map((payment) => (
            <li key={payment.id}>
              <Card className="shared-card">
                <PaymentRow
                  payment={payment}
                  selfId={selfId}
                  inbox
                  name={payment.displayName ?? t.balanceOther}
                  onAction={(kind) =>
                    setDialog({
                      kind,
                      householdId: payment.householdId,
                      counterpartyId: payment.debtorId,
                      paymentId: payment.id,
                    })
                  }
                />
              </Card>
            </li>
          ))}
        </ul>
      )}
      <PaymentReadLimit payments={balances.data?.reimbursements ?? []} />
      {selfId && dialog && (
        <PaymentDialog
          action={{ kind: dialog.kind, payment: currentPayment }}
          available={paymentActions(currentPayment, selfId).includes(
            dialog.kind,
          )}
          selfId={selfId}
          timeZone={timeZone}
          personal
          householdId={dialog.householdId}
          counterpartyId={dialog.counterpartyId}
          counterpartyName={currentPayment?.displayName ?? t.balanceOther}
          onDone={() => {
            resolved.current = true;
          }}
          onClose={() => setDialog(undefined)}
        />
      )}
    </section>
  );
}
