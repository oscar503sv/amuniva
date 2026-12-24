import { apiClient, unwrap } from "@amuniva/api-client";
import { queryOptions } from "@tanstack/react-query";

import type { invitationStates } from "../filters";

export const betaKey = ["console", "beta-invitations"] as const;
export function invitations(
  cursor?: string,
  status?: (typeof invitationStates)[number],
) {
  return queryOptions({
    queryKey: [...betaKey, cursor, status],
    queryFn: async ({ signal }) =>
      unwrap(
        await apiClient.GET("/console/api/v1/beta-invitations", {
          params: { query: { cursor, status } },
          signal,
        }),
      ),
    retry: false,
    gcTime: 0,
  });
}
