import type { ApiSchemas } from "@amuniva/api-client";
import { apiClient, unwrap } from "@amuniva/api-client";
import { useQuery } from "@tanstack/react-query";
import type { SpaceContext } from "../space-context";

export const budgetsPath = "/api/v1/spaces/{spaceId}/budgets";
export const budgetPath = "/api/v1/spaces/{spaceId}/budgets/{budgetId}";
export const allocationPath =
  "/api/v1/spaces/{spaceId}/budgets/{budgetId}/allocations/{categoryId}";

export const householdBudgetsPath =
  "/api/v1/spaces/{spaceId}/household-budgets";
export const householdBudgetPath =
  "/api/v1/spaces/{spaceId}/household-budgets/{budgetId}";
export const householdAllocationPath =
  "/api/v1/spaces/{spaceId}/household-budgets/{budgetId}/allocations/{categoryId}";
export const householdExpensePath =
  "/api/v1/spaces/{spaceId}/household-budgets/{budgetId}/expenses/{expenseId}";

export const budgetKeys = {
  all: (spaceId: string, scope: SpaceContext) =>
    ["finance", spaceId, "budgets", scope] as const,
  month: (spaceId: string, scope: SpaceContext, period: string) =>
    [...budgetKeys.all(spaceId, scope), "month", period] as const,
  detail: (
    spaceId: string,
    scope: SpaceContext,
    budgetId: string | undefined,
  ) => [...budgetKeys.all(spaceId, scope), "detail", budgetId] as const,
};

export function useBudgetMonth(
  spaceId: string,
  period: string,
  scope: SpaceContext = "personal",
) {
  const household = scope === "household";
  const month = useQuery({
    queryKey: budgetKeys.month(spaceId, scope, period),
    queryFn: async ({ signal }) => {
      const { budgets } = await unwrap(
        await apiClient.GET(household ? householdBudgetsPath : budgetsPath, {
          params: { path: { spaceId }, query: { from: period, to: period } },
          signal,
        }),
      );
      return budgets[0] ?? null;
    },
    ...(household
      ? { gcTime: 0, refetchOnWindowFocus: "always" as const }
      : {}),
    retry: false,
  });
  const budgetId = month.data?.id;
  const detail = useQuery<
    ApiSchemas["BudgetDetail"] | ApiSchemas["HouseholdBudgetDetail"]
  >({
    queryKey: budgetKeys.detail(spaceId, scope, budgetId),
    enabled: Boolean(budgetId) && month.isSuccess,
    queryFn: async ({ signal }) =>
      unwrap(
        await apiClient.GET(household ? householdBudgetPath : budgetPath, {
          params: { path: { spaceId, budgetId: budgetId! } },
          signal,
        }),
      ),
    ...(household
      ? { gcTime: 0, refetchOnWindowFocus: "always" as const }
      : {}),
    retry: false,
  });
  return { month, detail };
}
