import type { ApiSchemas } from "@amuniva/api-client";
import { Button, Card, EmptyState } from "@amuniva/ui";
import { Link } from "@tanstack/react-router";
import { formatMoney } from "../../lib/format";
import { useI18n } from "../../lib/i18n";
import type { Locale } from "../../lib/messages";
import type { Category } from "../../lib/queries/categories";
import { moneyStringToMinor } from "../movement-form/amount";
import type { BudgetEdit } from "./budget-dialog";
import { periodDates } from "./period";

export function budgetMoney(amount: string, locale: Locale, currency: string) {
  return formatMoney(moneyStringToMinor(amount, currency), locale, currency);
}

export function BudgetProgress({
  label,
  spent,
  limit,
  currency,
}: {
  label: string;
  spent: string;
  limit: string;
  currency: string;
}) {
  const { t, locale } = useI18n();
  const usage = BigInt(moneyStringToMinor(spent, currency));
  const cap = BigInt(moneyStringToMinor(limit, currency));
  const status =
    usage > cap ? "over" : usage * 5n >= cap * 4n ? "near" : "normal";
  // The integer is bounded to 0–100 and used for presentation only.
  const percent =
    usage <= 0n ? 0 : usage >= cap ? 100 : Number((usage * 100n) / cap);
  const statusText = {
    over: t.budgetOverspent,
    near: t.budgetNearLimit,
    normal: t.budgetNormal,
  }[status];
  const description = t.budgetProgress
    .replace("{spent}", budgetMoney(spent, locale, currency))
    .replace("{limit}", budgetMoney(limit, locale, currency))
    .replace("{status}", statusText);
  return (
    <div className="budget-progress" data-status={status}>
      <span>{statusText}</span>
      <progress
        max={100}
        value={percent}
        aria-label={label}
        aria-valuetext={description}
      />
    </div>
  );
}

export function BudgetSummary({
  budget,
  categories,
  canAssign,
  disabled,
  onEdit,
}: {
  budget: ApiSchemas["BudgetDetail"];
  categories: Category[];
  canAssign: boolean;
  disabled: boolean;
  onEdit: (edit: BudgetEdit) => void;
}) {
  const { t, locale } = useI18n();
  const { totals, totalLimit, currency, id: budgetId, period } = budget;
  const money = (amount: string) => budgetMoney(amount, locale, currency);
  const names = new Map(categories.map(({ id, name }) => [id, name]));
  const range = periodDates(period);
  const editLimit = () =>
    onEdit({ kind: "limit", budgetId, amount: totalLimit });
  return (
    <Card className="budget-results">
      <section className="budget-hero">
        <div>
          <h3>{t.budgetSpent}</h3>
          <p className="budget-hero__amount">{money(totals.spent)}</p>
        </div>
        {totalLimit !== null && totals.available !== null ? (
          <>
            <dl className="budget-metrics">
              <div>
                <dt>{t.budgetLimit}</dt>
                <dd>{money(totalLimit)}</dd>
              </div>
              <div>
                <dt>{t.budgetAvailable}</dt>
                <dd>{money(totals.available)}</dd>
              </div>
            </dl>
            <BudgetProgress
              label={t.budgetSpent}
              spent={totals.spent}
              limit={totalLimit}
              currency={currency}
            />
          </>
        ) : (
          <p>{t.budgetNoLimit}</p>
        )}
        {totals.allocationsExceedTotal && (
          <p className="budget-warning">{t.budgetExceedsLimit}</p>
        )}
        <Button variant="secondary" onClick={editLimit} disabled={disabled}>
          {totalLimit === null ? t.budgetSetLimit : t.budgetEditLimit}
        </Button>
      </section>
      <section className="budget-categories">
        <div className="budget-section-heading">
          <h3>{t.budgetAllocations}</h3>
          <Button
            icon="plus"
            onClick={() => onEdit({ kind: "assign", budgetId })}
            disabled={disabled || !canAssign}
          >
            {t.budgetAssign}
          </Button>
        </div>
        {!canAssign && <p>{t.budgetNoCategories}</p>}
        {budget.allocations.length === 0 && (
          <EmptyState icon="budget">
            <p>{t.budgetNoAllocations}</p>
          </EmptyState>
        )}
        <ul className="ui-list">
          {budget.allocations.map(
            ({ categoryId, allocated, spent, available }) => {
              const name = names.get(categoryId) ?? t.unknownCategory;
              return (
                <li key={categoryId} className="budget-category">
                  <h4>{name}</h4>
                  <dl className="budget-metrics">
                    <div>
                      <dt>{t.budgetAssigned}</dt>
                      <dd>{money(allocated)}</dd>
                    </div>
                    <div>
                      <dt>{t.budgetSpent}</dt>
                      <dd>{money(spent)}</dd>
                    </div>
                    <div>
                      <dt>{t.budgetAvailable}</dt>
                      <dd>{money(available)}</dd>
                    </div>
                  </dl>
                  <BudgetProgress
                    label={name}
                    spent={spent}
                    limit={allocated}
                    currency={currency}
                  />
                  <div className="budget-actions">
                    <Link
                      className="budget-link"
                      to="/app/activity"
                      search={{ categoryId, ...range }}
                      aria-label={`${t.budgetViewActivity} · ${name}`}
                    >
                      {t.budgetViewActivity}
                    </Link>
                    <Button
                      variant="secondary"
                      disabled={disabled}
                      aria-label={`${t.budgetEditAllocation} · ${name}`}
                      onClick={() =>
                        onEdit({
                          kind: "assign",
                          budgetId,
                          categoryId,
                          amount: allocated,
                        })
                      }
                    >
                      {t.budgetEditAllocation}
                    </Button>
                    <Button
                      variant="quiet"
                      className="budget-remove"
                      disabled={disabled}
                      aria-label={`${t.budgetRemoveAllocation} · ${name}`}
                      onClick={() =>
                        onEdit({ kind: "remove", budgetId, categoryId })
                      }
                    >
                      {t.budgetRemoveAllocation}
                    </Button>
                  </div>
                </li>
              );
            },
          )}
        </ul>
      </section>
      <section className="budget-unbudgeted">
        <h3>{t.budgetUnbudgeted}</h3>
        <p className="finance-total">{money(budget.unbudgeted.spent)}</p>
        <p>{t.budgetUnbudgetedHint}</p>
      </section>
      <Button
        variant="quiet"
        className="budget-remove"
        onClick={() => onEdit({ kind: "delete", budgetId })}
        disabled={disabled}
      >
        {t.budgetDelete}
      </Button>
    </Card>
  );
}
