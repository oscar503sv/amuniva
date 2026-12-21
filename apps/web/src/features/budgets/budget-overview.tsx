import { useMoneyFormat } from "../../lib/privacy";
import { moneyStringToMinor } from "../../lib/money";
import { EmptyState, Icon } from "@amuniva/ui";
import { Link } from "@tanstack/react-router";
import { useI18n } from "../../lib/i18n";
import { useBudgetMonth } from "../../lib/queries/budgets";
import { QueryState } from "../finance";
import { BudgetProgress, budgetUsage } from "./budget-progress";
import { currentPeriod } from "./period";
import "./budgets.css";

export function BudgetOverview({
  spaceId,
  timeZone,
}: {
  spaceId: string;
  timeZone: string;
}) {
  const { t, locale } = useI18n();
  const { renderMoney } = useMoneyFormat();
  const money = (amount: string, currency: string) =>
    renderMoney(moneyStringToMinor(amount, currency), locale, currency);
  const { month, detail } = useBudgetMonth(spaceId, currentPeriod(timeZone));
  const budget =
    month.isSuccess && month.data && detail.isSuccess ? detail.data : undefined;

  return (
    <section className="budget-overview">
      <h3>{t.budgetMonthStatus}</h3>
      <QueryState query={month} layout="summary" />
      {month.isSuccess && month.data && (
        <QueryState query={detail} layout="summary" />
      )}
      {budget && (
        <dl className="summary-metrics">
          <div>
            <dt>{t.budgetSpent}</dt>
            <dd>{money(budget.totals.spent, budget.currency)}</dd>
          </div>
          {budget.totals.available !== null && (
            <div>
              <dt>{t.budgetOverviewAvailable}</dt>
              <dd>{money(budget.totals.available, budget.currency)}</dd>
            </div>
          )}
        </dl>
      )}
      {budget?.totals.available != null && (
        <p>{t.budgetOverviewAvailableHelp}</p>
      )}
      {month.isSuccess && month.data === null && (
        <EmptyState
          icon="budget"
          title={t.budgetOverviewEmpty}
          description={t.budgetEmptyHint}
        />
      )}
      {budget &&
        (budget.totalLimit === null ? (
          <p>{t.budgetNoLimit}</p>
        ) : (
          <BudgetProgress
            label={t.budgetSpent}
            usage={budgetUsage(
              budget.totals.spent,
              budget.totalLimit,
              budget.currency,
            )}
            currency={budget.currency}
          />
        ))}
      <Link className="budget-link" to="/app/budgets">
        {t.budgetView}
        <Icon name="arrow" />
      </Link>
    </section>
  );
}
