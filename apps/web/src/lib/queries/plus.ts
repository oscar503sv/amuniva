import { apiClient, unwrap } from "@amuniva/api-client";
import { queryOptions } from "@tanstack/react-query";
export const plusQuery = queryOptions({
  queryKey: ["session", "plus"],
  queryFn: async ({ signal }) =>
    unwrap(await apiClient.GET("/api/v1/me/plus", { signal })),
  retry: false,
  gcTime: 0,
  refetchOnWindowFocus: "always",
  refetchInterval: 60000,
});
