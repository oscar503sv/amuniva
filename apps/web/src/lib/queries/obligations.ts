import { apiClient, unwrap } from "@amuniva/api-client";
import type { ApiPaths, ApiSchemas } from "@amuniva/api-client";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";

export type Obligation = ApiSchemas["Obligation"];
export type ObligationOccurrence = ApiSchemas["ObligationOccurrence"];
export type OccurrenceStatus = ApiSchemas["OccurrenceStatus"];
export type ObligationRecurrence = ApiSchemas["ObligationRecurrence"];

export const obligationsPath = "/api/v1/spaces/{spaceId}/obligations";
export const obligationPath =
  "/api/v1/spaces/{spaceId}/obligations/{obligationId}";
export const occurrencesPath =
  "/api/v1/spaces/{spaceId}/obligation-occurrences";
const summaryPath = "/api/v1/spaces/{spaceId}/obligation-occurrences/summary";
export const occurrencePath =
  "/api/v1/spaces/{spaceId}/obligation-occurrences/{occurrenceId}";

export const obligationKeys = {
  all: (spaceId: string) => ["finance", spaceId, "obligations"] as const,
  list: (spaceId: string) => [...obligationKeys.all(spaceId), "list"] as const,
  occurrences: (spaceId: string) =>
    ["finance", spaceId, "occurrences"] as const,
  occurrenceList: (spaceId: string, filters: OccurrenceFilters) =>
    [...obligationKeys.occurrences(spaceId), filters] as const,
  summary: (
    spaceId: string,
    monthFrom: string,
    monthTo: string,
    overdueFrom: string,
    overdueTo: string,
  ) =>
    [
      ...obligationKeys.occurrences(spaceId),
      "summary",
      { monthFrom, monthTo, overdueFrom, overdueTo },
    ] as const,
};

export type OccurrenceFilters = {
  from: string;
  to: string;
  status?: OccurrenceStatus;
};

export function useObligations(spaceId: string) {
  return useInfiniteQuery({
    queryKey: obligationKeys.list(spaceId),
    initialPageParam: undefined as string | undefined,
    queryFn: async ({ signal, pageParam }) =>
      unwrap(
        await apiClient.GET(obligationsPath, {
          signal,
          params: {
            path: { spaceId },
            query: { cursor: pageParam },
          },
        }),
      ),
    getNextPageParam: (last) => last.nextCursor ?? undefined,
    retry: false,
  });
}

// Resolve the type for each payment dialog, independently of list pagination.
// Keep the form stable during background finance invalidations.
export function usePaymentObligation(spaceId: string, obligationId: string) {
  return useQuery({
    queryKey: ["payment-obligation", spaceId, obligationId],
    gcTime: 0,
    staleTime: Infinity,
    refetchOnMount: "always",
    retry: false,
    queryFn: async ({ signal }) => {
      const item = await unwrap(
        await apiClient.GET(obligationPath, {
          signal,
          params: { path: { spaceId, obligationId } },
        }),
      );
      const validLink = (id: unknown) =>
        id === null || (typeof id === "string" && id.length > 0);
      if (
        item?.id !== obligationId ||
        !validLink(item.cardAccountId) ||
        !validLink(item.loanAccountId) ||
        (item.cardAccountId && item.loanAccountId)
      ) {
        throw new Error("Invalid payment obligation");
      }
      return item;
    },
  });
}

export function useOccurrences(
  spaceId: string,
  filters: OccurrenceFilters,
  enabled = true,
) {
  return useInfiniteQuery({
    queryKey: obligationKeys.occurrenceList(spaceId, filters),
    enabled,
    initialPageParam: undefined as string | undefined,
    queryFn: async ({ signal, pageParam }) =>
      unwrap(
        await apiClient.GET(occurrencesPath, {
          signal,
          params: {
            path: { spaceId },
            query: { ...filters, cursor: pageParam },
          },
        }),
      ),
    getNextPageParam: (last) => last.nextCursor ?? undefined,
    retry: false,
  });
}

export function useOccurrenceSummary(
  spaceId: string,
  bounds: ApiPaths[typeof summaryPath]["get"]["parameters"]["query"],
) {
  return useQuery({
    queryKey: obligationKeys.summary(
      spaceId,
      bounds.monthFrom,
      bounds.monthTo,
      bounds.overdueFrom,
      bounds.overdueTo,
    ),
    // Short tab round trips share the same completed aggregate. Local writes
    // still invalidate the occurrences prefix immediately.
    staleTime: 30_000,
    queryFn: async ({ signal }) =>
      unwrap(
        await apiClient.GET(summaryPath, {
          signal,
          params: { path: { spaceId }, query: bounds },
        }),
      ),
    retry: false,
  });
}
