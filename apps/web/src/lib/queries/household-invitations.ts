import { apiClient, unwrap } from "@amuniva/api-client";
import { skipToken, useQuery } from "@tanstack/react-query";

export const myHouseholdInvitationsKey = ["my-household-invitations"] as const;

// Invitations are addressed to a verified email, so the request is skipped
// until the profile says the address is verified.
export function useMyHouseholdInvitations(emailVerified: boolean) {
  return useQuery({
    queryKey: myHouseholdInvitationsKey,
    retry: false,
    enabled: emailVerified,
    queryFn: emailVerified
      ? async ({ signal }) =>
          unwrap(
            await apiClient.GET("/api/v1/household-invitations", { signal }),
          )
      : skipToken,
  });
}
