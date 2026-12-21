import { apiClient, unwrap } from "@amuniva/api-client";
import { useQuery } from "@tanstack/react-query";
import { spacesKey, householdRevalidateMs } from "./spaces";

export function useSpacePlan(spaceId: string) {
  return useQuery({
    queryKey: [...spacesKey, "plan", spaceId],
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
