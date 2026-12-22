import { apiClient, unwrap, type ApiSchemas } from "@amuniva/api-client";
import { useQuery } from "@tanstack/react-query";
import { spaceFinanceKey } from "./finance";
export type HomeGoal = ApiSchemas["HouseholdGoal"];
export const homeGoalsPath = "/api/v1/spaces/{spaceId}/household-goals";
export const homeGoalPath = "/api/v1/spaces/{spaceId}/household-goals/{goalId}";
export const homeDepositPath =
  "/api/v1/spaces/{spaceId}/household-goals/{goalId}/contributions";
export const homeUsePath =
  "/api/v1/spaces/{spaceId}/household-goals/{goalId}/uses";
export const homeGoalsKey = (spaceId: string) =>
  [...spaceFinanceKey(spaceId), "household-goals"] as const;
export function useHomeGoals(spaceId: string) {
  return useQuery({
    queryKey: homeGoalsKey(spaceId),
    retry: false,
    queryFn: async ({ signal }) =>
      unwrap(
        await apiClient.GET(homeGoalsPath, {
          params: { path: { spaceId } },
          signal,
        }),
      ),
  });
}
export function useMyHomeFunds(spaceId: string, enabled = true) {
  return useQuery({
    queryKey: [...spaceFinanceKey(spaceId), "household-earmarks"],
    enabled: enabled && Boolean(spaceId),
    retry: false,
    queryFn: async ({ signal }) =>
      unwrap(
        await apiClient.GET("/api/v1/spaces/{spaceId}/household-earmarks", {
          params: { path: { spaceId } },
          signal,
        }),
      ),
  });
}
