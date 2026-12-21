import { apiClient, unwrap } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { skipToken, useQuery } from "@tanstack/react-query";

export type HouseholdMember = ApiSchemas["HouseholdMember"];

export const householdMembersKey = ["household-members"] as const;

export function useHouseholdMembers(spaceId: string | undefined) {
  return useQuery({
    queryKey: membersKey(spaceId),
    retry: false,
    queryFn: spaceId
      ? async ({ signal }) =>
          unwrap(
            await apiClient.GET("/api/v1/spaces/{spaceId}/members", {
              params: { path: { spaceId } },
              signal,
            }),
          )
      : skipToken,
  });
}

export const membersKey = (spaceId?: string) =>
  [...householdMembersKey, spaceId] as const;
