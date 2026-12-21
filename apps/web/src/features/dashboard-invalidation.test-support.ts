import type { QueryClient } from "@tanstack/react-query";
import { waitFor } from "@testing-library/react";
import { expect } from "vitest";
import { accountsKey } from "../lib/queries/accounts";
import { budgetKeys } from "../lib/queries/budgets";
import { goalKeys } from "../lib/queries/goals";
import { obligationKeys } from "../lib/queries/obligations";
import { transactionsKey } from "../lib/queries/transactions";

export function watchDashboardInvalidation(
  client: QueryClient,
  spaceId: string,
) {
  const day = "2026-12-01";
  const keys = [
    [...accountsKey(spaceId), "list", "ACTIVE"],
    budgetKeys.month(spaceId, "personal", "2026-12"),
    budgetKeys.detail(spaceId, "personal", "budget"),
    obligationKeys.list(spaceId),
    obligationKeys.occurrenceList(spaceId, {
      from: day,
      to: day,
      status: "PENDING",
    }),
    obligationKeys.summary(spaceId, day, day, day, day),
    [...transactionsKey(spaceId), { limit: 5 }],
    [...goalKeys.all(spaceId), "ACTIVE"],
  ];
  const otherSpaceKey = [...goalKeys.all("other-space"), "ACTIVE"];
  const cache = client.getQueryCache();
  for (const queryKey of [...keys, otherSpaceKey]) {
    cache.build(client, { queryKey });
  }
  const invalidated: unknown[] = [];
  const unsubscribe = cache.subscribe((event) => {
    if (event.type === "updated" && event.action.type === "invalidate") {
      invalidated.push(event.query.queryKey);
    }
  });
  return async () => {
    try {
      await waitFor(() =>
        expect(invalidated).toEqual(expect.arrayContaining(keys)),
      );
      expect(invalidated).not.toContainEqual(otherSpaceKey);
    } finally {
      unsubscribe();
    }
  };
}
