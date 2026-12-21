import { apiClient, unwrap } from "@amuniva/api-client";
import { queryOptions } from "@tanstack/react-query";
import { hasSession } from "../api";

export const activeSessionsQuery = queryOptions({
  queryKey: ["session", "active"],
  queryFn: async ({ signal }) =>
    unwrap(await apiClient.GET("/api/v1/me/sessions", { signal })),
  retry: false,
  gcTime: 0,
});
export const confirmationSessionQuery = queryOptions({
  queryKey: ["session", "email-change"],
  queryFn: ({ signal }) => hasSession(signal),
  retry: false,
  gcTime: 0,
});

export const factorQuery = queryOptions({
  queryKey: ["session", "totp"],
  queryFn: async ({ signal }) =>
    unwrap(await apiClient.GET("/api/v1/me/totp", { signal })),
  retry: false,
  gcTime: 0,
});

export const deletionQuery = queryOptions({
  queryKey: ["session", "deletion"],
  queryFn: async ({ signal }) =>
    unwrap(await apiClient.GET("/api/v1/me/deletion", { signal })),
  retry: false,
  gcTime: 0,
});
