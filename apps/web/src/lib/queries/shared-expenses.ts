import type { QueryClient } from "@tanstack/react-query";
import { useEffect } from "react";
import { apiClient, unwrap } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { householdRevalidateMs } from "./spaces";
import {
  skipToken,
  useInfiniteQuery,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";

export type SharedExpense = ApiSchemas["HouseholdSharedExpense"];
export type SharedExpenseStatus = SharedExpense["status"];
export type SharedExpenseAllocation = SharedExpense["allocations"][number];
export type AllocationStatus = SharedExpenseAllocation["status"];
export type SharedExpenseInboxItem =
  ApiSchemas["SharedExpenseInbox"]["items"][number];
export type SharedExpenseContribution =
  ApiSchemas["HouseholdSharedExpenseContribution"];
export type DefaultSplitRule = ApiSchemas["HouseholdDefaultSplitRule"];
export type SharedExpenseRegistration = ApiSchemas["SharedExpenseRegistration"];
export type SharedExpenseCommand = ApiSchemas["SharedExpenseCommand"];

export const sharedExpensesPath = "/api/v1/spaces/{spaceId}/shared-expenses";
export const sharedExpensePath =
  "/api/v1/spaces/{spaceId}/shared-expenses/{expenseId}";
export const sharedExpenseCommandsPath =
  "/api/v1/spaces/{spaceId}/shared-expenses/{expenseId}/commands";
export const contributionsPath =
  "/api/v1/spaces/{spaceId}/shared-expenses/contributions";
export const defaultSplitPath =
  "/api/v1/spaces/{spaceId}/shared-expenses/default-split";

export const sharedExpenseKeys = {
  all: ["shared-expenses"] as const,
  household: (spaceId: string) => [...sharedExpenseKeys.all, spaceId] as const,
  list: (spaceId: string) =>
    [...sharedExpenseKeys.household(spaceId), "list"] as const,
  detail: (spaceId: string, expenseId: string) =>
    [...sharedExpenseKeys.household(spaceId), "detail", expenseId] as const,
  contributions: (spaceId: string) =>
    [...sharedExpenseKeys.household(spaceId), "contributions"] as const,
  defaultSplit: (spaceId: string) =>
    [...sharedExpenseKeys.household(spaceId), "default-split"] as const,
  inbox: ["shared-expense-inbox"] as const,
};

export function useSharedExpenses(spaceId: string) {
  return useInfiniteQuery({
    queryKey: sharedExpenseKeys.list(spaceId),
    initialPageParam: undefined as string | undefined,
    queryFn: async ({ pageParam, signal }) =>
      unwrap(
        await apiClient.GET(sharedExpensesPath, {
          params: { path: { spaceId }, query: { before: pageParam } },
          signal,
        }),
      ),
    getNextPageParam: (page) => page.nextCursor ?? undefined,
    retry: false,
  });
}

export function useSharedExpense(
  spaceId: string | undefined,
  expenseId: string,
) {
  return useQuery({
    queryKey: sharedExpenseKeys.detail(spaceId ?? "", expenseId),
    retry: false,
    queryFn: spaceId
      ? async ({ signal }) =>
          unwrap(
            await apiClient.GET(sharedExpensePath, {
              params: { path: { spaceId, expenseId } },
              signal,
            }),
          )
      : skipToken,
  });
}

export function useSharedExpenseContributions(spaceId: string) {
  return useQuery({
    queryKey: sharedExpenseKeys.contributions(spaceId),
    retry: false,
    queryFn: async ({ signal }) =>
      unwrap(
        await apiClient.GET(contributionsPath, {
          params: { path: { spaceId } },
          signal,
        }),
      ),
  });
}

export function useDefaultSplit(spaceId: string | undefined) {
  return useQuery({
    queryKey: sharedExpenseKeys.defaultSplit(spaceId ?? ""),
    retry: false,
    queryFn: spaceId
      ? async ({ signal }) =>
          unwrap(
            await apiClient.GET(defaultSplitPath, {
              params: { path: { spaceId } },
              signal,
            }),
          )
      : skipToken,
  });
}

class StaleInboxCursor extends Error {}

const inboxRecoveries = new WeakMap<QueryClient, Promise<void>>();
const inboxRecoveryListeners = new WeakMap<QueryClient, Set<() => void>>();
function recoverInbox(client: QueryClient) {
  const pending = inboxRecoveries.get(client);
  if (pending) return pending;
  if (
    !(
      client.getQueryState(sharedExpenseKeys.inbox)?.error instanceof
      StaleInboxCursor
    )
  )
    return;
  const recovery = client
    .resetQueries({ queryKey: sharedExpenseKeys.inbox, exact: true })
    .then(() => {
      if (client.getQueryState(sharedExpenseKeys.inbox)?.status === "success")
        inboxRecoveryListeners.get(client)?.forEach((notify) => notify());
    })
    .finally(() => inboxRecoveries.delete(client));
  inboxRecoveries.set(client, recovery);
  return recovery;
}

// This personal inbox can include tasks from former households as well.
// Other members add tasks at any time, so `revalidate` keeps a visible inbox
// current instead of reusing what the menu badge loaded earlier.
export function useSharedExpenseInbox(
  enabled = true,
  onRecovered?: () => void,
  revalidate = false,
) {
  const client = useQueryClient();
  const query = useInfiniteQuery({
    queryKey: sharedExpenseKeys.inbox,
    enabled,
    initialPageParam: undefined as string | undefined,
    queryFn: async ({ pageParam, signal }) => {
      const result = await apiClient.GET("/api/v1/me/shared-expense-inbox", {
        params: { query: { before: pageParam } },
        signal,
      });
      if (pageParam !== undefined && result.response.status === 400)
        throw new StaleInboxCursor();
      return unwrap(result);
    },
    getNextPageParam: (page) => page.nextCursor ?? undefined,
    retry: false,
    staleTime: 30_000,
    ...(revalidate
      ? {
          refetchOnMount: "always" as const,
          refetchInterval: householdRevalidateMs,
          refetchOnWindowFocus: "always" as const,
        }
      : {}),
  });
  useEffect(() => {
    if (!onRecovered) return;
    const listeners = inboxRecoveryListeners.get(client) ?? new Set();
    inboxRecoveryListeners.set(client, listeners);
    listeners.add(onRecovered);
    return () => {
      listeners.delete(onRecovered);
    };
  }, [client, onRecovered]);
  const { error } = query;
  useEffect(() => {
    if (error instanceof StaleInboxCursor) void recoverInbox(client);
  }, [client, error]);
  return query;
}

// Counts only the loaded first page: the badge shows "50+" when more exist.
export function useSharedExpenseInboxCount(
  enabled: boolean,
  revalidate = false,
) {
  const inbox = useSharedExpenseInbox(enabled, undefined, revalidate);
  const first = inbox.data?.pages[0];
  return {
    count: first?.items.length ?? 0,
    more: Boolean(first?.nextCursor),
  };
}

export type ExpenseAction =
  | "CONFIRM_PAYER"
  | "REJECT_PAYER"
  | "ACCEPT_EDIT"
  | "REJECT_EDIT"
  | "ACCEPT"
  | "REJECT"
  | "VOID"
  | "CONFIRM_VOID";

export function useExpenseFunding(
  spaceId: string | undefined,
  expenseId: string,
) {
  return useQuery({
    queryKey: ["finance", spaceId, "expense-funding", expenseId] as const,
    retry: false,
    queryFn: spaceId
      ? async ({ signal }) =>
          unwrap(
            await apiClient.GET(
              "/api/v1/spaces/{spaceId}/shared-expense-activity/{expenseId}/funding",
              {
                params: { path: { spaceId, expenseId } },
                signal,
              },
            ),
          )
      : skipToken,
  });
}
