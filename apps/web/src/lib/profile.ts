import { sessionIdentityKey } from "./queries/session";
import { apiClient, unwrap } from "@amuniva/api-client";
import { queryOptions } from "@tanstack/react-query";
import { ApiError, getProfile, type Profile } from "./api";

export const profileEditKey = ["profile", "edit"] as const;
export const profileKey = ["session", "profile"] as const;
export class ProfileChanged extends Error {}

export const profileQuery = queryOptions({
  queryKey: profileKey,
  queryFn: async ({ client, signal }) => {
    // Profile has no user ID. Check before publishing the new data to observers.
    const previous = client.getQueryData<Profile>(profileKey);
    const fresh = await getProfile(signal);
    if (previous && previous.email !== fresh.email) throw new ProfileChanged();
    return fresh;
  },
  retry: false,
  gcTime: 0,
});

export function sessionRequestSignal(signal: AbortSignal) {
  const timeoutMs = 10_000;
  if (
    typeof AbortSignal.any === "function" &&
    typeof AbortSignal.timeout === "function"
  ) {
    return AbortSignal.any([signal, AbortSignal.timeout(timeoutMs)]);
  }
  if (signal.aborted) return signal;

  const combined = new AbortController();
  const cancel = () => {
    clearTimeout(timer);
    combined.abort(signal.reason);
  };
  const timer = setTimeout(() => {
    signal.removeEventListener("abort", cancel);
    combined.abort(
      new DOMException("Session request timed out", "TimeoutError"),
    );
  }, timeoutMs);
  signal.addEventListener("abort", cancel, { once: true });
  return combined.signal;
}

// The profile response has no user ID. Cache the identity of its authenticated session separately.
export const sessionIdentityQuery = queryOptions({
  queryKey: sessionIdentityKey,
  queryFn: async ({ signal }) =>
    unwrap(
      await apiClient.GET("/api/v1/auth/session", {
        signal: sessionRequestSignal(signal),
      }),
    ),
  staleTime: Infinity,
  retry: false,
});

export function isUnauthenticated(error: unknown): boolean {
  return error instanceof ApiError && error.status === 401;
}
