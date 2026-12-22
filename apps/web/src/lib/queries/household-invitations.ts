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

export function storedInvitationToken() {
  try {
    return (
      window.sessionStorage.getItem(invitationTokenStorageKey) ?? undefined
    );
  } catch {
    return undefined;
  }
}

export function consumeInvitationToken() {
  try {
    const stored = window.sessionStorage.getItem(invitationTokenStorageKey);
    if (stored) window.sessionStorage.removeItem(invitationTokenStorageKey);
    return stored ?? "";
  } catch {
    return "";
  }
}
export function saveInvitationToken(token: string) {
  try {
    window.sessionStorage.setItem(invitationTokenStorageKey, token);
  } catch {
    // Ignore storage failures; the link remains unusable without a session.
  }
}
export const householdInvitationsKey = ["household-invitations"] as const;
export const invitationsKey = (spaceId: string) =>
  [...householdInvitationsKey, spaceId] as const;
export const invitationPreviewKey = (token: string) =>
  ["household-invitation-preview", token] as const;

export async function listInvitations(spaceId: string, signal: AbortSignal) {
  return unwrap(
    await apiClient.GET("/api/v1/spaces/{spaceId}/invitations", {
      params: { path: { spaceId } },
      signal,
    }),
  );
}

export function invitationRedirect(search: Record<string, unknown>): {
  redirect?: "/household-invitations";
} {
  const { redirect } = search;
  return redirect === "/household-invitations" ? { redirect } : {};
}
