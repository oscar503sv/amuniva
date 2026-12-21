import { apiClient, unwrap } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { moneyStringToMinor } from "../../features/movement-form/amount";

export type Obligation = ApiSchemas["Obligation"];
export type ObligationOccurrence = ApiSchemas["ObligationOccurrence"];
export type OccurrenceStatus = ApiSchemas["OccurrenceStatus"];
export type ObligationRecurrence = ApiSchemas["ObligationRecurrence"];

export const obligationsPath = "/api/v1/spaces/{spaceId}/obligations";
export const obligationPath =
  "/api/v1/spaces/{spaceId}/obligations/{obligationId}";
export const occurrencesPath =
  "/api/v1/spaces/{spaceId}/obligation-occurrences";
export const occurrencePath =
  "/api/v1/spaces/{spaceId}/obligation-occurrences/{occurrenceId}";

export const obligationKeys = {
  all: (spaceId: string) => ["finance", spaceId, "obligations"] as const,
  list: (spaceId: string) => [...obligationKeys.all(spaceId), "list"] as const,
  occurrences: (spaceId: string) =>
    ["finance", spaceId, "occurrences"] as const,
  occurrenceList: (spaceId: string, filters: OccurrenceFilters) =>
    [...obligationKeys.occurrences(spaceId), filters] as const,
  paidIds: (spaceId: string, from: string, to: string) =>
    [...obligationKeys.occurrences(spaceId), "paid", { from, to }] as const,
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

async function fetchOccurrencePages(
  spaceId: string,
  filters: OccurrenceFilters,
  signal: AbortSignal,
) {
  const occurrences: ObligationOccurrence[] = [];
  let cursor: string | undefined;
  for (let page = 0; page < 50; page++) {
    const result = await unwrap(
      await apiClient.GET(occurrencesPath, {
        signal,
        params: {
          path: { spaceId },
          query: { ...filters, cursor },
        },
      }),
    );
    occurrences.push(...result.occurrences);
    if (!result.nextCursor) return { occurrences, partial: false };
    cursor = result.nextCursor;
  }
  return { occurrences, partial: true };
}

export function useOccurrenceSummary(
  spaceId: string,
  bounds: {
    monthFrom: string;
    monthTo: string;
    overdueFrom: string;
    overdueTo: string;
  },
) {
  return useQuery({
    queryKey: obligationKeys.summary(
      spaceId,
      bounds.monthFrom,
      bounds.monthTo,
      bounds.overdueFrom,
      bounds.overdueTo,
    ),
    queryFn: async ({ signal }) => {
      const [month, overdue] = await Promise.all([
        fetchOccurrencePages(
          spaceId,
          {
            from: bounds.monthFrom,
            to: bounds.monthTo,
            status: "PENDING",
          },
          signal,
        ),
        fetchOccurrencePages(
          spaceId,
          {
            from: bounds.overdueFrom,
            to: bounds.overdueTo,
            status: "PENDING",
          },
          signal,
        ),
      ]);
      let monthPendingMinor = 0n;
      for (const occurrence of month.occurrences) {
        monthPendingMinor += BigInt(
          moneyStringToMinor(occurrence.expectedAmount, occurrence.currency),
        );
      }
      return {
        monthPendingMinor: monthPendingMinor.toString(),
        overdueCount: overdue.occurrences.length,
        monthPartial: month.partial,
        overduePartial: overdue.partial,
      };
    },
    retry: false,
  });
}

export function usePaidOccurrenceTransactionIds(
  spaceId: string,
  from: string,
  to: string,
  enabled = true,
) {
  return useQuery({
    queryKey: obligationKeys.paidIds(spaceId, from, to),
    enabled,
    queryFn: async ({ signal }) => {
      const { occurrences } = await fetchOccurrencePages(
        spaceId,
        { from, to, status: "PAID" },
        signal,
      );
      return occurrences
        .map((occurrence) => occurrence.transactionId)
        .filter((id): id is string => Boolean(id));
    },
    retry: false,
  });
}
