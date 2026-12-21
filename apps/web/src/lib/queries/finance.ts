import type { QueryClient } from "@tanstack/react-query";

export function invalidateSpaceFinance(client: QueryClient, spaceId: string) {
  return client.invalidateQueries({ queryKey: spaceFinanceKey(spaceId) });
}

export const financeKey = ["finance"] as const;
export const spaceFinanceKey = (spaceId: string) =>
  [...financeKey, spaceId] as const;
