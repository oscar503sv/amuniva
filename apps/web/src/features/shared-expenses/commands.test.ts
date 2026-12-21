import { QueryClient } from "@tanstack/react-query";
import { expect, it } from "vitest";
import { budgetKeys } from "../../lib/queries/budgets";
import { sharedExpenseKeys } from "../../lib/queries/shared-expenses";
import { spacesKey } from "../../lib/queries/spaces";
import {
  personalBalancesKey,
  settlementKey,
} from "../../lib/queries/settlements";
import {
  commandImpact,
  invalidateSharedExpenses,
} from "../../lib/commands/shared-expenses";

it.each([
  ["REJECT_PAYER", false, false],
  ["REJECT", true, false],
  ["ACCEPT", true, true],
  ["ACCEPT_EDIT", true, true],
  ["REJECT_EDIT", true, true],
  ["CONFIRM_PAYER", true, true],
  ["VOID", true, true],
  ["CONFIRM_VOID", true, true],
] as const)(
  "invalidates only the projections affected by %s",
  async (action, balances, ledger) => {
    const client = new QueryClient();
    client.setQueryData(spacesKey, [
      { id: "mine", kind: "PERSONAL", role: "OWNER" },
    ]);
    const checks: [readonly unknown[], boolean][] = [
      [sharedExpenseKeys.list("home"), true],
      [sharedExpenseKeys.detail("home", "expense"), true],
      [sharedExpenseKeys.inbox, true],
      [sharedExpenseKeys.defaultSplit("home"), false],
      [sharedExpenseKeys.list("other"), false],
      [sharedExpenseKeys.contributions("home"), balances],
      [[...settlementKey("home"), "balances"], balances],
      [[...settlementKey("home"), "payments"], balances],
      [personalBalancesKey, balances],
      [["finance", "mine", "transactions", {}], ledger],
      [["finance", "mine", "transaction", "detail"], ledger],
      [["finance", "mine", "accounts", "list", "ALL"], ledger],
      [["finance", "mine", "accounts", "detail", "account"], ledger],
      [budgetKeys.detail("mine", "personal", "budget"), ledger],
      [budgetKeys.month("home", "household", "2026-12"), balances],
      [budgetKeys.detail("home", "household", "budget"), balances],
      [budgetKeys.month("home", "personal", "2026-12"), false],
      [budgetKeys.detail("home", "personal", "budget"), false],
      [budgetKeys.detail("other", "household", "budget"), false],
      [["finance", "mine", "goals", "ACTIVE"], ledger],
      [["finance", "mine", "occurrences", "summary"], false],
      [["finance", "mine", "reminders"], false],
      [["finance", "other", "accounts"], false],
    ];
    for (const [key] of checks) client.setQueryData(key, "cached");
    await invalidateSharedExpenses(client, "home", commandImpact(action));
    for (const [key, expected] of checks) {
      expect(
        client.getQueryState(key)?.isInvalidated,
        JSON.stringify(key),
      ).toBe(expected);
    }
    client.clear();
  },
);
