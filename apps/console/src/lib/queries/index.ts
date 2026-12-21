import { apiClient, unwrap } from "@amuniva/api-client";
import { queryOptions } from "@tanstack/react-query";
export const me = queryOptions({
  queryKey: ["console", "me"],
  queryFn: async ({ signal }) => {
    const result = await apiClient.GET("/console/api/v1/me", { signal });
    if (result.response.status === 401) return null;
    return unwrap(result);
  },
  refetchOnWindowFocus: (query) => Boolean(query.state.data),
  retry: false,
  gcTime: 0,
});
export const roles = queryOptions({
  queryKey: ["console", "roles"],
  queryFn: async ({ signal }) =>
    unwrap(await apiClient.GET("/console/api/v1/roles", { signal })),
  retry: false,
  gcTime: 0,
});
export const audit = queryOptions({
  queryKey: ["console", "audit"],
  queryFn: async ({ signal }) =>
    unwrap(await apiClient.GET("/console/api/v1/audit", { signal })),
  retry: false,
  gcTime: 0,
});

export const operations = queryOptions({
  queryKey: ["console", "operations"],
  queryFn: async ({ signal }) =>
    unwrap(await apiClient.GET("/console/api/v1/operations", { signal })),
  gcTime: 0,
  retry: false,
});
