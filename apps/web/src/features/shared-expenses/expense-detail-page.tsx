import { Button, Card } from "@amuniva/ui";
import { Link } from "@tanstack/react-router";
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

export function SharedExpenseDetailPage({ expenseId }: { expenseId: string }) {
  const { t } = useI18n();
  return (
    <HouseholdScope fallback={<PageHeader>{t.sharedExpenseDetail}</PageHeader>}>
      {(context) => (
        <ExpenseDetail
          key={`${context.spaceId}/${expenseId}`}
          context={context}
          expenseId={expenseId}
        />
      )}
    </HouseholdScope>
  );
}

function ExpenseDetail({
  context,
  expenseId,
}: {
  context: HouseholdContext;
  expenseId: string;
}) {
  const { t, locale } = useI18n();
  const { renderMoney } = useMoneyFormat();
  const query = useSharedExpense(context.spaceId, expenseId);
  const [action, setAction] = useState<ExpenseAction>();
  const page = useRef<HTMLDivElement>(null);
  const resolved = useRef(false);

  // The button that opened the dialog may disappear once the expense
  // changes, so focus returns to the heading after the refresh.
  const settled = !action && !query.isFetching;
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
  return (
    <div className="shared-page" ref={page}>
      <PageHeader actions={null} breadcrumb={<BackLink />}>
        {expense.description}
      </PageHeader>
      <Card className="shared-summary">
        <div className="shared-summary__top">
          <p className="shared-summary__total">
            {renderMoney(expense.totalMinor, locale)}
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
                  {renderMoney(allocation.amountMinor, locale)}
                </span>
                <AllocationStatusChip status={allocation.status} />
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
        {actions.length === 0 ? (
          <p className="shared-hint">{t.sharedNoActions}</p>
        ) : (
          <div className="shared-actions">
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
