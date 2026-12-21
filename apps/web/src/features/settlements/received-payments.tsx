import { Card, Icon } from "@amuniva/ui";
import { useEffect, useRef, useState, type ReactNode } from "react";
import { useI18n } from "../../lib/i18n";
import {
  usePersonalBalances,
  useSettlementIdentity,
} from "../../lib/queries/settlements";
import { QueryState } from "../finance";
import {
  activePayment,
  openPaymentLimit,
  PaymentReadLimit,
  PaymentRow,
  otherParty,
  paymentActions,
  type RowAction,
} from "./balances";
import { PaymentDialog } from "./payment-dialog";

export function ReceivedPayments({
  timeZone,
  summary,
}: {
  timeZone: string;
  summary: (count: number | "capped" | undefined) => ReactNode;
}) {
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
  const disputes = balances.data?.reimbursements.filter(
    (payment) => payment.debtorId === selfId && payment.status === "DISPUTED",
  );
  const ready = selfId && balances.isSuccess && identity.isSuccess;
  const capped =
    (balances.data?.reimbursements.filter(activePayment).length ?? 0) >=
    openPaymentLimit;
  const count =
    ready && incoming && disputes
      ? capped
        ? "capped"
        : incoming.length + disputes.length
      : undefined;

  function list(rows: typeof incoming) {
    if (!selfId || !rows?.length) return null;
    return (
      <ul className="shared-list">
        {rows.map((payment) => (
          <li key={payment.id}>
            <Card className="shared-card">
              {payment.status === "DISPUTED" && (
                <h3>{payment.displayName ?? t.balanceOther}</h3>
              )}
              <PaymentRow
                payment={payment}
                selfId={selfId}
                inbox={payment.status === "PENDING_CONFIRMATION"}
                name={payment.displayName ?? t.balanceOther}
                onAction={(kind) =>
                  setDialog({
                    kind,
                    householdId: payment.householdId,
                    counterpartyId: otherParty(payment, selfId),
                    paymentId: payment.id,
                  })
                }
              />
            </Card>
          </li>
        ))}
      </ul>
    );
  }
  return (
    <>
      {summary(count)}
      <section className="shared-section">
        <h2 ref={heading} tabIndex={-1}>
          {t.reimbursementInbox}
        </h2>
        <QueryState query={balances} layout="list" />
        <QueryState query={identity} />
        {ready && !capped && incoming?.length === 0 && (
          <p className="shared-clear">
            <Icon name="check" />
            {t.reimbursementInboxEmpty}
          </p>
        )}
        {list(incoming)}
        {selfId && !!disputes?.length && <h2>{t.reimbursementDisputes}</h2>}
        {list(disputes)}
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
    </>
  );
}
