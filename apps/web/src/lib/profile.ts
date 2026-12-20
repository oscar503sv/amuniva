import { apiClient, unwrap } from "@amuniva/api-client";
import { queryOptions } from "@tanstack/react-query";
import { ApiError, getProfile } from "./api";

export const profileKey = ["session", "profile"] as const;
export const profileQuery = queryOptions({
  queryKey: profileKey,
  queryFn: ({ signal }) => getProfile(signal),
  retry: false,
  gcTime: 0,
});

// The profile response has no user ID. Cache the identity of its authenticated session separately.
export function sessionRequestSignal(signal: AbortSignal) {
  return AbortSignal.any([signal, AbortSignal.timeout(10_000)]);
}

export const sessionIdentityQuery = queryOptions({
  queryKey: ["session", "settlement-identity"] as const,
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
