import { apiClient, unwrap } from "@amuniva/api-client";
import { useQuery } from "@tanstack/react-query";

export const budgetsPath = "/api/v1/spaces/{spaceId}/budgets";
export const budgetPath = "/api/v1/spaces/{spaceId}/budgets/{budgetId}";
export const allocationPath =
  "/api/v1/spaces/{spaceId}/budgets/{budgetId}/allocations/{categoryId}";

export const budgetKeys = {
  all: (spaceId: string) => ["finance", spaceId, "budgets"] as const,
  month: (spaceId: string, period: string) =>
    [...budgetKeys.all(spaceId), "month", period] as const,
  detail: (spaceId: string, budgetId: string | undefined) =>
    [...budgetKeys.all(spaceId), "detail", budgetId] as const,
};

export function useBudgetMonth(spaceId: string, period: string) {
  const month = useQuery({
    queryKey: budgetKeys.month(spaceId, period),
    queryFn: async ({ signal }) => {
      const { budgets } = await unwrap(
        await apiClient.GET(budgetsPath, {
          params: { path: { spaceId }, query: { from: period, to: period } },
          signal,
        }),
      );
      return budgets[0] ?? null;
    },
    retry: false,
  });
  const budgetId = month.data?.id;
  const detail = useQuery({
    queryKey: budgetKeys.detail(spaceId, budgetId),
    enabled: Boolean(budgetId) && month.isSuccess,
    queryFn: async ({ signal }) =>
      unwrap(
        await apiClient.GET(budgetPath, {
          params: { path: { spaceId, budgetId: budgetId! } },
          signal,
        }),
      ),
    retry: false,
  });
  return { month, detail };
}
