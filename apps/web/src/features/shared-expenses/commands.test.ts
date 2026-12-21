import { QueryClient } from "@tanstack/react-query";
import { expect, it } from "vitest";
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
      [["finance", "mine", "budgets", "detail", "budget"], ledger],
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
