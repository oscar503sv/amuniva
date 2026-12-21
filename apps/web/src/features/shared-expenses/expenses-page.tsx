import { ExpenseLinks } from "./expense-links";
import { Button, Card, EmptyState, Icon } from "@amuniva/ui";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { PageHeader } from "../../layout/page-header";
import { useI18n } from "../../lib/i18n";
import { useMoneyFormat } from "../../lib/privacy";
import {
  useDefaultSplit,
  useSharedExpenses,
} from "../../lib/queries/shared-expenses";
import type { SharedExpense } from "../../lib/queries/shared-expenses";
import { QueryState } from "../finance";
import { formatCivilDate } from "../../lib/obligation-dates";
import { Contributions } from "./contributions";
import { methodLabel } from "./expense-actions";
import { HouseholdScope } from "./household-scope";
import type { HouseholdContext } from "./household-scope";
import { RegisterExpenseDialog } from "./register-dialog";
import { ExpenseStatusChip } from "./status-chip";
import "./shared-expenses.css";

export function SharedExpensesPage({ timeZone }: { timeZone: string }) {
  const { t } = useI18n();
  return (
    <HouseholdScope
      fallback={
        <PageHeader actions={null} back="household">
          {t.sharedExpenses}
        </PageHeader>
      }
    >
      {(context) => (
        <ExpensesWorkspace
          key={context.spaceId}
          context={context}
          timeZone={timeZone}
        />
      )}
    </HouseholdScope>
  );
}

function ExpensesWorkspace({
  context,
  timeZone,
}: {
  context: HouseholdContext;
  timeZone: string;
}) {
  const { t } = useI18n();
  const { spaceId, personalSpaceId, members } = context;
  const [registering, setRegistering] = useState(false);
  const rule = useDefaultSplit(spaceId);
  // The household rule only pre-fills; if it can't load, equal shares apply.
  const ready = Boolean(personalSpaceId) && !rule.isPending;
  return (
    <div className="shared-page">
      <PageHeader
        back="household"
        actions={
          <Button
            icon="plus"
            disabled={!ready}
            onClick={() => setRegistering(true)}
          >
            {t.sharedExpenseNew}
          </Button>
        }
      >
        {t.sharedExpenses}
      </PageHeader>
      <p className="page-description">{t.sharedExpensesIntro}</p>
      <Contributions spaceId={spaceId} />
      <ExpenseList context={context} />
      {registering && personalSpaceId && (
        <RegisterExpenseDialog
          spaceId={spaceId}
          personalSpaceId={personalSpaceId}
          members={members}
          rule={rule.data}
          timeZone={timeZone}
          onClose={() => setRegistering(false)}
        />
      )}
    </div>
  );
}

function ExpenseList({ context }: { context: HouseholdContext }) {
  const { t } = useI18n();
  const query = useSharedExpenses(context.spaceId);
  const expenses = query.data?.pages.flatMap(({ items }) => items) ?? [];
  return (
    <section className="shared-section" aria-labelledby="shared-list-title">
      <h2 id="shared-list-title">{t.sharedExpenses}</h2>
      <QueryState query={query} layout="cards" />
      {query.isSuccess &&
        (expenses.length === 0 ? (
          <EmptyState
            icon="expense"
            title={t.sharedExpenseEmpty}
            description={t.sharedExpenseEmptyHint}
          />
        ) : (
          <ul className="shared-list">
            {expenses.map((expense) => (
              <li key={expense.id}>
                <ExpenseCard expense={expense} selfId={context.selfId} />
              </li>
            ))}
          </ul>
        ))}
      {query.hasNextPage && (
        <Button
          variant="secondary"
          busy={query.isFetchingNextPage}
          onClick={() => void query.fetchNextPage()}
        >
          {t.sharedExpenseMore}
        </Button>
      )}
    </section>
  );
}

function ExpenseCard({
  expense,
  selfId,
}: {
  expense: SharedExpense;
  selfId: string | undefined;
}) {
  const { t, locale } = useI18n();
  const { renderMoney } = useMoneyFormat();
  const mine = expense.allocations.find(({ userId }) => userId === selfId);
  return (
    <Card className="shared-card">
      <header className="shared-card__header">
        <h3>
          <Link
            to="/app/household/expenses/$expenseId"
            params={{ expenseId: expense.id }}
            aria-label={t.sharedExpenseOpen.replace(
              "{description}",
              expense.description,
            )}
          >
            {expense.description} <Icon name="arrow" />
          </Link>
        </h3>
        <ExpenseStatusChip status={expense.status} />
        {expense.adjustmentOf && (
          <span className="shared-card__meta">
            {t.settlementAdjustmentLabel}
          </span>
        )}
      </header>
      <ExpenseLinks expense={expense} />
      <p className="shared-card__total">
        {renderMoney(expense.deltaMinor ?? expense.totalMinor, locale)}
      </p>
      <p className="shared-card__meta">
        <time dateTime={expense.expenseDate}>
          <Icon name="calendar" />
          {formatCivilDate(expense.expenseDate, locale)}
        </time>
        <span aria-hidden="true"> · </span>
        {t.sharedExpensePaidBy.replace(
          "{name}",
          expense.payerDeleted
            ? t.deletedAccount
            : (expense.payerName ?? t.householdUnnamedMember),
        )}
        <span aria-hidden="true"> · </span>
        {t[methodLabel[expense.splitMethod]]}
      </p>
      {mine && expense.payerId !== selfId && (
        <p className="shared-card__meta">
          {t.sharedYou}:{" "}
          {renderMoney(mine.allocationDeltaMinor ?? mine.amountMinor, locale)}
        </p>
      )}
    </Card>
  );
}
