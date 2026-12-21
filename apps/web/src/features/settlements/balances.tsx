import { MemberMark } from "../../layout/member-mark";
import { Button, Card, EmptyState, Icon } from "@amuniva/ui";
import { useEffect, useRef, useState } from "react";
import { useI18n } from "../../lib/i18n";
import { useMoneyFormat } from "../../lib/privacy";
import { useHouseholdMembers } from "../../lib/queries/household-members";
import { useHouseholdSpace } from "../../lib/queries/spaces";
import { QueryState } from "../finance";
import { useAnchorHeading } from "../household";
import { formatCivilDate } from "../../lib/obligation-dates";
import { PaymentDialog, disputeLabels, paymentLabels } from "./payment-dialog";
import type { PaymentAction } from "./payment-dialog";
import {
  usePersonalBalances,
  useSettlementIdentity,
} from "../../lib/queries/settlements";
import type { Payment, Position } from "../../lib/queries/settlements";

type Pair = {
  householdId: string;
  id: string;
  name: string;
  position?: Position;
  payments: Payment[];
};

export const openPaymentLimit = 100;
export function activePayment(payment: Payment) {
  return (
    payment.status === "PENDING_CONFIRMATION" || payment.status === "DISPUTED"
  );
}

export function otherParty(payment: Payment, selfId: string) {
  return payment.creditorId === selfId ? payment.debtorId : payment.creditorId;
}

export function PairList({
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
                        <h3 className="shared-name">
                          <MemberMark name={pair.name} />
                          {pair.name}
                        </h3>
                      </header>
                      <p className="shared-position">
                        <Icon
                          name={
                            net === 0n
                              ? "check"
                              : net < 0n
                                ? "expense"
                                : "income"
                          }
                        />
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
                            icon="transfer"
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
    <details className="shared-history">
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

const paymentTone = {
  PENDING_CONFIRMATION: ["wait", "clock"],
  DISPUTED: ["bad", "alert"],
  CONFIRMED: ["ok", "check"],
  CANCELLED: ["muted", "reverse"],
} as const;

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
      <p
        className={
          name
            ? "shared-prompt"
            : `shared-chip shared-chip--${paymentTone[payment.status][0]}`
        }
      >
        <Icon name={paymentTone[payment.status][1]} />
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

export function PaymentReadLimit({ payments }: { payments: Payment[] }) {
  const { t } = useI18n();
  const open = payments.filter(activePayment).length;
  return open >= openPaymentLimit || payments.length - open >= 50 ? (
    <p className="shared-hint">{t.reimbursementReadLimit}</p>
  ) : null;
}

export type RowAction = Exclude<PaymentAction["kind"], "REGISTER">;

export function paymentActions(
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

export function PaymentRow({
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
              icon={
                action === "CONFIRM"
                  ? "check"
                  : action === "DISPUTE"
                    ? "alert"
                    : "close"
              }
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
        ensure(
          payment.householdId,
          id,
          payment.accountDeleted ? t.deletedAccount : payment.displayName,
        ).payments.push(payment);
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
