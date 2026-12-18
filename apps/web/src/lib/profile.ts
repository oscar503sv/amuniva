import { queryOptions } from "@tanstack/react-query";
import { ApiError, getProfile } from "./api";

export const profileKey = ["session", "profile"] as const;
export const profileQuery = queryOptions({
  queryKey: profileKey,
  queryFn: ({ signal }) => getProfile(signal),
  retry: false,
  gcTime: 0,
});

export function isUnauthenticated(error: unknown): boolean {
  return error instanceof ApiError && error.status === 401;
}
