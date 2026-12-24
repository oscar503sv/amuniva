import { apiClient, unwrap } from "@amuniva/api-client";
import { useQuery } from "@tanstack/react-query";
import { todayInTimeZone } from "../effective-date";
import {
  firstStepsPreference,
  hideFirstSteps,
} from "../first-steps-preference";
import { budgetsPath } from "./budgets";
import { spaceFinanceKey } from "./finance";

function month(period: string, offset: number) {
  const date = new Date(period + "-01T00:00:00Z");
  date.setUTCMonth(date.getUTCMonth() + offset);
  return date.toISOString().slice(0, 7);
}

async function findBudget(
  spaceId: string,
  period: string,
  signal: AbortSignal,
) {
  // Creation allows -60 to +12 months. A budget can age out of that
  // window, so go back to the space's creation (UUIDv7 milliseconds).
  // Allow a month on each side for changes of profile time zone.
  const created =
    spaceId[14] === "7"
      ? new Date(parseInt(spaceId.slice(0, 13).replace("-", ""), 16))
          .toISOString()
          .slice(0, 7)
      : period;
  const earliest = month(created < period ? created : period, -61);
  let from = period;
  let to = month(period, 13);
  for (;;) {
    const { budgets } = await unwrap(
      await apiClient.GET(budgetsPath, {
        signal,
        params: { path: { spaceId }, query: { from, to } },
      }),
    );
    if (budgets.length)
      return { any: true, current: budgets.some((b) => b.period === period) };
    if (from === earliest) return { any: false, current: false };
    // Both ends are inclusive and the API accepts at most 24 months.
    to = month(from, -1);
    from = month(from, -24);
    if (from < earliest) from = earliest;
  }
}

async function hasMovement(spaceId: string, signal: AbortSignal) {
  const { transactions } = await unwrap(
    await apiClient.GET("/api/v1/spaces/{spaceId}/transactions", {
      signal,
      params: {
        path: { spaceId },
        query: { type: "INCOME,EXPENSE", limit: 1 },
      },
    }),
  );
  return transactions.some(
    ({ type }) => type === "INCOME" || type === "EXPENSE",
  );
}

export function useFirstSteps(
  spaceId: string,
  timeZone: string,
  enabled: boolean,
) {
  const period = todayInTimeZone(timeZone).slice(0, 7);
  return useQuery({
    queryKey: [...spaceFinanceKey(spaceId), "first-steps", period],
    enabled,
    // Never replay a pending step on return from a creation form.
    gcTime: 0,
    retry: false,
    queryFn: async ({ signal }) => {
      const { key, hidden } = await firstStepsPreference(spaceId);
      if (hidden) return null;
      const [movement, budget] = await Promise.all([
        hasMovement(spaceId, signal),
        findBudget(spaceId, period, signal),
      ]);
      if (movement && budget.any) {
        // Finished for good: later visits need no progress requests.
        hideFirstSteps(key);
        return null;
      }
      return { key, movement, budget };
    },
  });
}
