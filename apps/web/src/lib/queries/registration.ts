import { apiClient, unwrap } from "@amuniva/api-client";
import { queryOptions } from "@tanstack/react-query";

export const registrationPolicy = queryOptions({
  queryKey: ["registration-policy"],
  queryFn: async ({ signal }) =>
    unwrap(await apiClient.GET("/api/v1/auth/registration", { signal })),
  retry: false,
  gcTime: 0,
});
