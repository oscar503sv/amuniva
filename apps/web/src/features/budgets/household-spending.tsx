import type { ApiSchemas } from "@amuniva/api-client";
import { Card, Select } from "@amuniva/ui";
import { Link } from "@tanstack/react-router";
import { useI18n } from "../../lib/i18n";
import { useMoneyFormat } from "../../lib/privacy";
import { moneyStringToMinor } from "../../lib/money";
import { formatDate } from "../../lib/format";
import type { BudgetCommand } from "../../lib/commands/budgets";

type HouseholdBudget = ApiSchemas["HouseholdBudgetDetail"];

export function PaidBy({
  payments,
  currency,
}: {
  payments: ApiSchemas["BudgetContributions"];
  currency: string;
}) {
  const { t, locale } = useI18n();
  const { renderMoney } = useMoneyFormat();
  if (!payments.length) return null;
  return (
    <dl className="budget-payers" aria-label={t.budgetPaidBy}>
      {payments.map(({ memberKey, displayName, former, paid }) => (
        <div key={former ? "former" : memberKey}>
          <dt>
            {former
              ? t.budgetFormer
              : (displayName ?? t.householdUnnamedMember)}
          </dt>
          <dd>
            {renderMoney(moneyStringToMinor(paid, currency), locale, currency)}
          </dd>
        </div>
      ))}
    </dl>
  );
}

export function HouseholdSpending({
  budget,
  disabled,
  submit,
}: {
  budget: HouseholdBudget;
  disabled: boolean;
  submit: (command: BudgetCommand) => void;
}) {
  const { t, locale } = useI18n();
  const { renderMoney } = useMoneyFormat();
  const { categories, contributions, currency, expenses, allocations } = budget;
  const outside = categories.filter(
    (c) =>
      c.contributions.length && !allocations.some((a) => a.categoryId === c.id),
  );
  return (
    <Card className="budget-household-payments">
      <h3>{t.budgetPaidBy}</h3>
      <p className="budget-hint">
        {contributions.length ? t.budgetPaidHint : t.budgetNoPayments}
      </p>
      <PaidBy payments={contributions} currency={currency} />
      {outside.map((c) => (
        <section key={c.id}>
          <h4>
            {t[`budget${c.code}`]} · {t.budgetUnbudgeted} ·{" "}
            {renderMoney(
              moneyStringToMinor(c.spent, currency),
              locale,
              currency,
            )}
          </h4>
          <PaidBy payments={c.contributions} currency={currency} />
        </section>
      ))}
      {budget.uncategorized.length > 0 && (
        <section>
          <h4>{t.budgetNoCategory}</h4>
          <PaidBy payments={budget.uncategorized} currency={currency} />
        </section>
      )}
      {expenses.length > 0 && (
        <details>
          <summary>{t.budgetClassify}</summary>
          <p className="budget-hint">{t.budgetClassifyHint}</p>
          <ul>
            {expenses.map((expense, index) => {
              const label = `${t.budgetExpense} ${index + 1} · ${formatDate(new Date(expense.date), locale, "UTC")}`;
              return (
                <li key={expense.id}>
                  <Link
                    className="budget-link"
                    to="/app/household/expenses/$expenseId"
                    params={{ expenseId: expense.id }}
                  >
                    {label}
                  </Link>
                  <strong>
                    {renderMoney(
                      moneyStringToMinor(expense.amount, currency),
                      locale,
                      currency,
                    )}
                  </strong>
                  <Select
                    aria-label={`${t.budgetChooseCategory} · ${label}`}
                    disabled={disabled}
                    value={expense.categoryId ?? ""}
                    onChange={(event) =>
                      submit({
                        kind: "classify",
                        budgetId: budget.id,
                        expenseId: expense.id,
                        categoryId: event.target.value || null,
                      })
                    }
                  >
                    <option value="">{t.budgetNoCategory}</option>
                    {categories.map((c) => (
                      <option key={c.id} value={c.id}>
                        {t[`budget${c.code}`]}
                      </option>
                    ))}
                  </Select>
                </li>
              );
            })}
          </ul>
        </details>
      )}
    </Card>
  );
}
