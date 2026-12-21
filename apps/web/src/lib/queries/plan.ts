import { apiClient, unwrap } from "@amuniva/api-client";
import { useQuery } from "@tanstack/react-query";
import { householdRevalidateMs } from "./spaces";

export const spacePlanKey = (spaceId: string) => ["space-plan", spaceId] as const;

export function useSpacePlan(spaceId: string) {
  return useQuery({
    queryKey: spacePlanKey(spaceId),
    queryFn: async ({ signal }) =>
      unwrap(
        await apiClient.GET("/api/v1/spaces/{spaceId}/plan", {
          params: { path: { spaceId } },
          signal,
        }),
      ),
    retry: false,
    gcTime: 0,
    refetchInterval: householdRevalidateMs,
    refetchOnWindowFocus: "always",
  });
}
