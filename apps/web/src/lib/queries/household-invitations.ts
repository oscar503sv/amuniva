import { apiClient, unwrap } from "@amuniva/api-client";
import { skipToken, useQuery } from "@tanstack/react-query";

export const invitationTokenStorageKey = "amuniva.household-invitation-token";
export const myHouseholdInvitationsKey = ["my-household-invitations"] as const;

// Invitations are addressed to a verified email, so the request is skipped
// until the profile says the address is verified.
export function useMyHouseholdInvitations(emailVerified: boolean) {
  return useQuery({
    queryKey: myHouseholdInvitationsKey,
    retry: false,
    // Accepting or declining invalidates this key, so a short staleTime only
    // avoids redundant refetches from the several components that read it.
    staleTime: 30_000,
    enabled: emailVerified,
    queryFn: emailVerified
      ? async ({ signal }) =>
          unwrap(
            await apiClient.GET("/api/v1/household-invitations", { signal }),
          )
      : skipToken,
  });
}
