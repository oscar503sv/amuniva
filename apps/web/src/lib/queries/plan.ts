import { type ApiSchemas, apiClient, unwrap } from "@amuniva/api-client";
import { skipToken, useQuery } from "@tanstack/react-query";
import { householdRevalidateMs } from "./spaces";

export const allPlansKey = ["space-plan"] as const;
export const spacePlanKey = (spaceId?: string) =>
  [...allPlansKey, spaceId] as const;

export function useSpacePlan(
  spaceId?: string,
  role?: ApiSchemas["Space"]["role"],
) {
  const query = useQuery({
    // Never reuse an admin count when household permissions change.
    queryKey: role ? [...spacePlanKey(spaceId), role] : spacePlanKey(spaceId),
    queryFn: spaceId
      ? async ({ signal }) =>
          unwrap(
            await apiClient.GET("/api/v1/spaces/{spaceId}/plan", {
              params: { path: { spaceId } },
              signal,
            }),
          )
      : skipToken,
    retry: false,
    gcTime: 0,
    refetchInterval: householdRevalidateMs,
    refetchOnWindowFocus: "always",
  });
  return query.isSuccess && query.data.enforced ? query.data : undefined;
}
