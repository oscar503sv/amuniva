import type { ApiSchemas } from "@amuniva/api-client";
import { Button, Card, EmptyState, Icon } from "@amuniva/ui";
import { Link } from "@tanstack/react-router";
import { useMoneyFormat } from "../../lib/privacy";
import { useI18n } from "../../lib/i18n";
import type { Category } from "../../lib/queries/categories";
import { moneyStringToMinor } from "../../lib/money";
import type { BudgetEdit } from "./budget-dialog";
import { BudgetProgress, budgetUsage, priority } from "./budget-progress";
import { PaidBy } from "./household-spending";
import { periodDates } from "./period";

type BudgetProps = {
  budget: ApiSchemas["BudgetDetail"];
  disabled: boolean;
  onEdit: (edit: BudgetEdit) => void;
};

function useBudgetMoney(currency: string) {
  const { locale } = useI18n();
  const { renderMoney } = useMoneyFormat();
  return (amount: string) =>
    renderMoney(moneyStringToMinor(amount, currency), locale, currency);
}

export function BudgetSummary({ budget, disabled, onEdit }: BudgetProps) {
  const { t } = useI18n();
  const { totals, totalLimit, currency, id: budgetId } = budget;
  const money = useBudgetMoney(currency);
  const usage =
    totalLimit === null
      ? null
      : budgetUsage(totals.spent, totalLimit, currency);
  return (
    <Card className="budget-summary">
      <div className="budget-panels">
        <section className="budget-hero summary-hero">
          {usage && (
            <BudgetProgress
              ring
              label={t.budgetSpent}
              usage={usage}
              currency={currency}
            />
          )}
          <div className="budget-figures">
            <h3>{t.budgetSpent}</h3>
            <p className="summary-amount">{money(totals.spent)}</p>
            {totalLimit !== null && totals.available !== null ? (
              <dl className="summary-metrics">
                <div>
                  <dt>{t.budgetLimit}</dt>
                  <dd>{money(totalLimit)}</dd>
                </div>
                <div>
                  <dt>{t.budgetAvailable}</dt>
                  <dd data-over={usage?.status === "over"}>
                    {money(totals.available)}
                  </dd>
                </div>
              </dl>
            ) : (
              <p className="budget-hint">{t.budgetNoLimit}</p>
            )}
            <Button
              variant="secondary"
              icon={totalLimit === null ? "plus" : "edit"}
              disabled={disabled}
              onClick={() =>
                onEdit({ kind: "limit", budgetId, amount: totalLimit })
              }
            >
              {totalLimit === null ? t.budgetSetLimit : t.budgetEditLimit}
            </Button>
          </div>
        </section>
        <div className="budget-breakdown">
          <section>
            <Icon name="budget" />
            <div>
              <h3>{t.budgetAllocatedTotal}</h3>
              <p>{money(totals.allocated)}</p>
            </div>
          </section>
          {totals.allocationsExceedTotal && (
            <p className="budget-warning">
              <Icon name="alert" />
              {t.budgetExceedsLimit}
            </p>
          )}
          <section>
            <Icon name="expense" />
            <div>
              <h3>{t.budgetUnbudgeted}</h3>
              <p>{money(budget.unbudgeted.spent)}</p>
            </div>
          </section>
          <p className="budget-hint">{t.budgetUnbudgetedHint}</p>
          <div className="budget-month-actions">
            <Button
              variant="quiet"
              icon="trash"
              onClick={() => onEdit({ kind: "delete", budgetId })}
              disabled={disabled}
            >
              {t.budgetDelete}
            </Button>
          </div>
        </div>
      </div>
    </Card>
  );
}

export function BudgetCategories({
  budget,
  categories,
  canAssign,
  household,
  disabled,
  onEdit,
}: BudgetProps & {
  categories: Category[];
  canAssign: boolean;
  household?: ApiSchemas["HouseholdBudgetDetail"];
}) {
  const { t } = useI18n();
  const { currency, id: budgetId, period } = budget;
  const money = useBudgetMoney(currency);
  const names = new Map(categories.map(({ id, name }) => [id, name]));
  const range = periodDates(period);
  const rows = budget.allocations
    .map((allocation) => ({
      ...allocation,
      usage: budgetUsage(allocation.spent, allocation.allocated, currency),
    }))
    .sort((a, b) => priority[a.usage.status] - priority[b.usage.status]);

  return (
    <section className="budget-categories">
      <div className="budget-section-heading">
        <h3>{t.budgetAllocations}</h3>
        {canAssign && (
          <Button
            icon="plus"
            onClick={() => onEdit({ kind: "assign", budgetId })}
            disabled={disabled}
          >
            {t.budgetAssign}
          </Button>
        )}
      </div>
      {!canAssign && <p className="budget-hint">{t.budgetNoCategories}</p>}
      {rows.length === 0 ? (
        <Card>
          <EmptyState icon="budget" title={t.budgetNoAllocations} />
        </Card>
      ) : (
        <ul className="budget-grid" aria-label={t.budgetAllocations}>
          {rows.map(({ categoryId, allocated, spent, available, usage }) => {
            const name = names.get(categoryId) ?? t.unknownCategory;
            return (
              <li key={categoryId}>
                <Card className="budget-category">
                  <h4>{name}</h4>
                  <BudgetProgress
                    label={name}
                    usage={usage}
                    currency={currency}
                  />
                  <dl className="summary-metrics">
                    <div>
                      <dt>{t.budgetCategorySpent}</dt>
                      <dd>{money(spent)}</dd>
                    </div>
                    <div>
                      <dt>{t.budgetAssigned}</dt>
                      <dd>{money(allocated)}</dd>
                    </div>
                    <div>
                      <dt>{t.budgetAvailable}</dt>
                      <dd data-over={usage.status === "over"}>
                        {money(available)}
                      </dd>
                    </div>
                  </dl>
                  {household && (
                    <PaidBy
                      currency={currency}
                      payments={
                        household.categories.find((c) => c.id === categoryId)
                          ?.contributions ?? []
                      }
                    />
                  )}
                  <div className="budget-tools">
                    {!household && (
                      <Link
                        className="budget-link"
                        to="/app/activity"
                        search={{ categoryId, ...range }}
                        aria-label={`${t.budgetViewActivity} · ${name}`}
                      >
                        {t.budgetViewActivity}
                        <Icon name="arrow" />
                      </Link>
                    )}
                    <Button
                      variant="quiet"
                      disabled={disabled}
                      aria-label={`${t.budgetEditAllocation} · ${name}`}
                      onClick={() =>
                        onEdit({
                          kind: "assign",
                          budgetId,
                          categoryId,
                          name,
                          amount: allocated,
                        })
                      }
                    >
                      {t.budgetEdit}
                    </Button>
                    <Button
                      variant="quiet"
                      className="budget-remove"
                      disabled={disabled}
                      aria-label={`${t.budgetRemoveAllocation} · ${name}`}
                      onClick={() =>
                        onEdit({ kind: "remove", budgetId, categoryId, name })
                      }
                    >
                      {t.budgetRemove}
                    </Button>
                  </div>
                </Card>
              </li>
            );
          })}
        </ul>
      )}
    </section>
  );
}
