import {
  canCloseExpense,
  ExpenseSettlementDialog,
} from "../settlements/expense-dialog";
import type { ExpenseSettlementAction } from "../settlements/expense-dialog";
import { Button, Card } from "@amuniva/ui";
import { Link, useNavigate } from "@tanstack/react-router";
import { useEffect, useRef, useState } from "react";
import { PageHeader } from "../../layout/page-header";
import { missingResource } from "../../lib/errors";
import { useI18n } from "../../lib/i18n";
import { useMoneyFormat } from "../../lib/privacy";
import { useSharedExpense } from "../../lib/queries/shared-expenses";
import { QueryState, ResourceNotFound } from "../finance";
import { formatCivilDate } from "../obligations/dates";
import { ExpenseActionDialog } from "./action-dialog";
import {
  actionLabel,
  availableActions,
  dangerActions,
  methodLabel,
  signedExpenseShare,
} from "./expense-actions";
import type { ExpenseAction } from "./expense-actions";
import { HouseholdScope } from "./household-scope";
import type { HouseholdContext } from "./household-scope";
import { AllocationStatusChip, ExpenseStatusChip } from "./status-chip";
import "./shared-expenses.css";

function BackLink() {
  const { t } = useI18n();
  return <Link to="/app/household/expenses">{t.sharedExpenseBack}</Link>;
}

// A malformed id never reaches the API: it is not found by definition.
export function InvalidSharedExpense() {
  return <ResourceNotFound back={<BackLink />} />;
}

export function SharedExpenseDetailPage({
  expenseId,
  timeZone = "America/El_Salvador",
}: {
  expenseId: string;
  timeZone?: string;
}) {
  const { t } = useI18n();
  return (
    <HouseholdScope fallback={<PageHeader>{t.sharedExpenseDetail}</PageHeader>}>
      {(context) => (
        <ExpenseDetail
          key={`${context.spaceId}/${expenseId}`}
          context={context}
          expenseId={expenseId}
          timeZone={timeZone}
        />
      )}
    </HouseholdScope>
  );
}

function ExpenseDetail({
  context,
  expenseId,
  timeZone,
}: {
  context: HouseholdContext;
  expenseId: string;
  timeZone: string;
}) {
  const { t, locale } = useI18n();
  const { renderMoney } = useMoneyFormat();
  const query = useSharedExpense(context.spaceId, expenseId);
  const [action, setAction] = useState<ExpenseAction>();
  const [settlement, setSettlement] = useState<ExpenseSettlementAction>();
  const navigate = useNavigate();
  const page = useRef<HTMLDivElement>(null);
  const resolved = useRef(false);

  // The button that opened the dialog may disappear once the expense
  // changes, so focus returns to the heading after the refresh.
  const settled = !action && !settlement && !query.isFetching;
  useEffect(() => {
    if (!resolved.current || !settled) return;
    resolved.current = false;
    page.current?.querySelector<HTMLElement>("h1")?.focus();
  }, [settled, query.dataUpdatedAt]);

  if (query.isError && missingResource(query.error))
    return <ResourceNotFound back={<BackLink />} />;
  if (!query.isSuccess)
    return (
      <>
        <PageHeader actions={null} breadcrumb={<BackLink />}>
          {t.sharedExpenseDetail}
        </PageHeader>
        <QueryState query={query} />
      </>
    );

  const expense = query.data;
  const actions = availableActions(expense, context.selfId);
  const payer = expense.payerId === context.selfId;
  const confirmed =
    expense.status === "CONFIRMED" || expense.status === "DISPUTED";
  const adjust = expense.allowedSettlementActions.includes("ADJUST");
  const close = canCloseExpense(expense, context);
  return (
    <div className="shared-page" ref={page}>
      <PageHeader actions={null} breadcrumb={<BackLink />}>
        {expense.description}
      </PageHeader>
      <Card className="shared-summary">
        <div className="shared-summary__top">
          <p className="shared-summary__total">
            {renderMoney(expense.deltaMinor ?? expense.totalMinor, locale)}
          </p>
          <ExpenseStatusChip status={expense.status} />
        </div>
        <dl className="shared-facts">
          <div>
            <dt>{t.sharedExpenseDate}</dt>
            <dd>
              <time dateTime={expense.expenseDate}>
                {formatCivilDate(expense.expenseDate, locale)}
              </time>
            </dd>
          </div>
          <div>
            <dt>{t.sharedFormPayer}</dt>
            <dd>{expense.payerName ?? t.householdUnnamedMember}</dd>
          </div>
          {expense.registeredById !== expense.payerId && (
            <div>
              <dt>{t.sharedRegisteredBy}</dt>
              <dd>{expense.registeredByName ?? t.householdUnnamedMember}</dd>
            </div>
          )}
          <div>
            <dt>{t.sharedExpenseMethod}</dt>
            <dd>{t[methodLabel[expense.splitMethod]]}</dd>
          </div>
        </dl>
      </Card>

      <section className="shared-section" aria-labelledby="shared-parts-title">
        <h2 id="shared-parts-title">{t.sharedParts}</h2>
        <ul className="shared-parts">
          {expense.allocations.map((allocation) => (
            <li key={allocation.userId}>
              <Card className="shared-part">
                <span className="shared-part__name">
                  {allocation.displayName ?? t.householdUnnamedMember}
                  {allocation.userId === context.selfId && (
                    <span className="shared-part__you"> ({t.sharedYou})</span>
                  )}
                </span>
                <span className="shared-part__amount">
                  {renderMoney(
                    signedExpenseShare(expense, allocation.amountMinor),
                    locale,
                  )}
                </span>
                <AllocationStatusChip status={allocation.status} />
                {payer &&
                  confirmed &&
                  !expense.adjustmentOf &&
                  allocation.userId !== expense.payerId &&
                  allocation.settlementPolicy !== "NO_REIMBURSEMENT" &&
                  BigInt(allocation.amountMinor) > 0n &&
                  ["PENDING", "ACCEPTED", "REJECTED"].includes(
                    allocation.status,
                  ) && (
                    <Button
                      variant="secondary"
                      onClick={() =>
                        setSettlement({ kind: "gift", allocation })
                      }
                    >
                      {t.settlementGift}
                    </Button>
                  )}
              </Card>
            </li>
          ))}
        </ul>
      </section>

      <section
        className="shared-section"
        aria-labelledby="shared-actions-title"
      >
        <h2 id="shared-actions-title">{t.sharedActions}</h2>
        {actions.length === 0 && !adjust && !close ? (
          <p className="shared-hint">{t.sharedNoActions}</p>
        ) : (
          <div className="shared-actions">
            {adjust && (
              <Button
                variant="secondary"
                onClick={() => setSettlement({ kind: "adjust" })}
              >
                {t.settlementAdjust}
              </Button>
            )}
            {close && (
              <Button
                variant="secondary"
                onClick={() => setSettlement({ kind: "close" })}
              >
                {t.settlementClose}
              </Button>
            )}
            {actions.map((candidate) => (
              <Button
                key={candidate}
                variant={dangerActions.has(candidate) ? "secondary" : "primary"}
                onClick={() => setAction(candidate)}
              >
                {t[actionLabel[candidate]]}
              </Button>
            ))}
          </div>
        )}
      </section>

      {settlement && (
        <ExpenseSettlementDialog
          context={context}
          expense={expense}
          action={settlement}
          timeZone={timeZone}
          onClose={() => setSettlement(undefined)}
          onDone={(adjustmentId) => {
            resolved.current = true;
            if (adjustmentId)
              void navigate({
                to: "/app/household/expenses/$expenseId",
                params: { expenseId: adjustmentId },
              });
          }}
        />
      )}
      {action && (
        <ExpenseActionDialog
          spaceId={context.spaceId}
          expenseId={expense.id}
          action={action}
          onDone={() => {
            resolved.current = true;
          }}
          onClose={() => setAction(undefined)}
        />
      )}
    </div>
  );
}
