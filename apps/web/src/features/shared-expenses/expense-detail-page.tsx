import { MemberMark } from "../../layout/member-mark";
import { canCloseExpense, ExpenseSettlementDialog } from "../settlements";
import type { ExpenseSettlementAction } from "../settlements";
import { ExpenseLinks } from "./expense-links";
import { Button, Card, LoadingState } from "@amuniva/ui";
import { Link, useNavigate } from "@tanstack/react-router";
import { lazy, Suspense, useEffect, useRef, useState } from "react";
import { PageHeader } from "../../layout/page-header";
import { missingResource } from "../../lib/errors";
import { useI18n } from "../../lib/i18n";
import { useMoneyFormat } from "../../lib/privacy";
import { useSharedExpense } from "../../lib/queries/shared-expenses";
import { QueryState, ResourceNotFound } from "../finance";
import { formatCivilDate } from "../../lib/obligation-dates";
import { ExpenseActionDialog } from "./action-dialog";
import {
  actionLabel,
  availableActions,
  dangerActions,
  methodLabel,
} from "./expense-actions";
import type { ExpenseAction } from "./expense-actions";
import { HouseholdScope } from "./household-scope";
import type { HouseholdContext } from "./household-scope";
import { AllocationStatusChip, ExpenseStatusChip } from "./status-chip";
import "./shared-expenses.css";

const EditDialog = lazy(() => import("./edit-dialog"));

// A malformed id never reaches the API: it is not found by definition.
export function InvalidSharedExpense() {
  return <ResourceNotFound back="expenses" />;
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
    <HouseholdScope
      fallback={
        <PageHeader back="expenses">{t.sharedExpenseDetail}</PageHeader>
      }
    >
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
  const { renderMoney, hidden } = useMoneyFormat();
  const query = useSharedExpense(context.spaceId, expenseId);
  const [editing, setEditing] = useState(false);
  const [action, setAction] = useState<ExpenseAction>();
  const [settlement, setSettlement] = useState<ExpenseSettlementAction>();
  const navigate = useNavigate();
  const page = useRef<HTMLDivElement>(null);
  const resolved = useRef(false);

  // The button that opened the dialog may disappear once the expense
  // changes, so focus returns to the heading after the refresh.
  const settled = !editing && !action && !settlement && !query.isFetching;
  useEffect(() => {
    if (!resolved.current || !settled) return;
    resolved.current = false;
    page.current?.querySelector<HTMLElement>("h1")?.focus();
  }, [settled, query.dataUpdatedAt]);

  if (query.isError && missingResource(query.error))
    return <ResourceNotFound back="expenses" />;
  if (!query.isSuccess)
    return (
      <>
        <PageHeader actions={null} back="expenses">
          {t.sharedExpenseDetail}
        </PageHeader>
        <QueryState query={query} layout="page" />
      </>
    );

  const expense = query.data;
  const actions = availableActions(expense, context.selfId);
  const adjust = expense.allowedSettlementActions.includes("ADJUST");
  const close = canCloseExpense(expense, context);
  return (
    <div className="shared-page" ref={page}>
      <PageHeader actions={null} back="expenses">
        {expense.description}
      </PageHeader>
      <Card className="shared-summary">
        <div className="shared-summary__top">
          <p className="shared-summary__total">
            {renderMoney(expense.deltaMinor ?? expense.totalMinor, locale)}
          </p>
          <ExpenseStatusChip status={expense.status} />
        </div>
        <ExpenseLinks expense={expense} />
        {expense.adjustmentOf && (
          <Link
            to="/app/household/expenses/$expenseId"
            params={{ expenseId: expense.adjustmentOf }}
          >
            {t.settlementAdjustmentLabel} · {t.settlementOriginalExpense}
          </Link>
        )}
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
            <dd>
              {expense.payerDeleted
                ? t.deletedAccount
                : (expense.payerName ?? t.householdUnnamedMember)}
            </dd>
          </div>
          {expense.registeredById !== expense.payerId && (
            <div>
              <dt>{t.sharedRegisteredBy}</dt>
              <dd>
                {expense.registeredByDeleted
                  ? t.deletedAccount
                  : (expense.registeredByName ?? t.householdUnnamedMember)}
              </dd>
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
                <MemberMark
                  name={
                    allocation.accountDeleted
                      ? t.deletedAccount
                      : (allocation.displayName ?? t.householdUnnamedMember)
                  }
                />
                <span className="shared-part__name">
                  {allocation.accountDeleted
                    ? t.deletedAccount
                    : (allocation.displayName ?? t.householdUnnamedMember)}
                  {allocation.userId === context.selfId && (
                    <span className="shared-part__you"> ({t.sharedYou})</span>
                  )}
                </span>
                <span className="shared-part__amount">
                  {renderMoney(
                    allocation.allocationDeltaMinor ?? allocation.amountMinor,
                    locale,
                  )}
                </span>
                <AllocationStatusChip status={allocation.status} />
                {allocation.allowedSettlementActions.includes("FORGIVE") && (
                  <Button
                    variant="secondary"
                    icon="household"
                    onClick={() => setSettlement({ kind: "gift", allocation })}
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
        {actions.length === 0 && !expense.canEdit && !adjust && !close ? (
          <p className="shared-hint">{t.sharedNoActions}</p>
        ) : (
          <div className="shared-actions">
            {expense.canEdit &&
              (hidden ? (
                <p>{t.sharedEditPrivate}</p>
              ) : (
                <Button
                  variant="secondary"
                  icon="edit"
                  disabled={!context.personalSpaceId}
                  onClick={() => setEditing(true)}
                >
                  {t.sharedEdit}
                </Button>
              ))}
            {adjust && (
              <Button
                variant="secondary"
                icon="edit"
                onClick={() => setSettlement({ kind: "adjust" })}
              >
                {t.settlementAdjust}
              </Button>
            )}
            {close && (
              <Button
                variant="secondary"
                icon="archive"
                onClick={() => setSettlement({ kind: "close" })}
              >
                {t.settlementClose}
              </Button>
            )}
            {actions.map((candidate) => (
              <Button
                key={candidate}
                icon={dangerActions.has(candidate) ? "close" : "check"}
                variant={dangerActions.has(candidate) ? "secondary" : "primary"}
                onClick={() => setAction(candidate)}
              >
                {t[actionLabel[candidate]]}
              </Button>
            ))}
          </div>
        )}
      </section>

      {editing && !hidden && (
        <Suspense fallback={<LoadingState label={t.loading} layout="cards" />}>
          <EditDialog
            context={context}
            expense={expense}
            timeZone={timeZone}
            onClose={() => setEditing(false)}
            onRegistered={(id) =>
              void navigate({
                to: "/app/household/expenses/$expenseId",
                params: { expenseId: id },
              })
            }
          />
        </Suspense>
      )}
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
