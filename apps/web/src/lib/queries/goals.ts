import { apiClient, unwrap } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";

export type Goal = ApiSchemas["Goal"];
export type GoalStatus = ApiSchemas["GoalStatus"];

export const goalsPath = "/api/v1/spaces/{spaceId}/goals";
export const goalPath = "/api/v1/spaces/{spaceId}/goals/{goalId}";
export const goalUsesPath = "/api/v1/spaces/{spaceId}/goals/{goalId}/uses";
export const goalContributionsPath =
  "/api/v1/spaces/{spaceId}/goals/{goalId}/contributions";
export const voidGoalContributionPath =
  "/api/v1/spaces/{spaceId}/goals/{goalId}/contributions/{contributionId}/void";

export const goalKeys = {
  all: (spaceId: string) => ["finance", spaceId, "goals"] as const,
  detail: (spaceId: string, goalId: string) =>
    [...goalKeys.all(spaceId), "detail", goalId] as const,
};

export function useGoals(spaceId: string, status: GoalStatus) {
  return useQuery({
    queryKey: [...goalKeys.all(spaceId), status],
    queryFn: async ({ signal }) =>
      (
        await unwrap(
          await apiClient.GET(goalsPath, {
            params: { path: { spaceId }, query: { status } },
            signal,
          }),
        )
      ).goals,
    retry: false,
  });
}

export function useGoal(spaceId: string, goalId: string) {
  return useQuery({
    queryKey: goalKeys.detail(spaceId, goalId),
    queryFn: async ({ signal }) =>
      unwrap(
        await apiClient.GET(goalPath, {
          params: { path: { spaceId, goalId } },
          signal,
        }),
      ),
    retry: false,
  });
}

export function useGoalContributions(spaceId: string, goalId: string) {
  return useInfiniteQuery({
    queryKey: [...goalKeys.detail(spaceId, goalId), "contributions"],
    initialPageParam: undefined as string | undefined,
    queryFn: async ({ pageParam, signal }) =>
      unwrap(
        await apiClient.GET(goalContributionsPath, {
          params: { path: { spaceId, goalId }, query: { cursor: pageParam } },
          signal,
        }),
      ),
    getNextPageParam: (page) => page.nextCursor ?? undefined,
    retry: false,
  });
}
