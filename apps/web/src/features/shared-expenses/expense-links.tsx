import { Link } from "@tanstack/react-router";
import { useI18n } from "../../lib/i18n";
import type { SharedExpense } from "../../lib/queries/shared-expenses";

export function ExpenseLinks({
  expense,
}: {
  expense: Pick<SharedExpense, "replaces" | "replacedBy">;
}) {
  const { t } = useI18n();
  return (
    <>
      {expense.replaces && (
        <Link
          to="/app/household/expenses/$expenseId"
          params={{ expenseId: expense.replaces }}
        >
          {t.sharedPrevious}
        </Link>
      )}
      {expense.replacedBy && (
        <Link
          to="/app/household/expenses/$expenseId"
          params={{ expenseId: expense.replacedBy }}
        >
          {t.sharedReplacement}
        </Link>
      )}
    </>
  );
}
