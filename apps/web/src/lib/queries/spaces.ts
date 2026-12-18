import { apiClient, unwrap } from "@amuniva/api-client";
import { useQuery } from "@tanstack/react-query";

export const spacesKey = ["spaces"] as const;

export function usePersonalSpace() {
  return useQuery({
    queryKey: spacesKey,
    queryFn: async ({ signal }) =>
      unwrap(await apiClient.GET("/api/v1/spaces", { signal })),
    select: (spaces) =>
      spaces.find(({ kind, role }) => kind === "PERSONAL" && role === "OWNER"),
    retry: false,
  });
}
