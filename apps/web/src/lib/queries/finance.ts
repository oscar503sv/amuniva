import type { QueryClient } from "@tanstack/react-query";

export function invalidateSpaceFinance(client: QueryClient, spaceId: string) {
  return client.invalidateQueries({ queryKey: spaceFinanceKey(spaceId) });
}

// Drop inactive snapshots so navigation cannot briefly replay old category names.
// Keep mounted forms in place while their queries refresh.
export function refreshCategoryNames(client: QueryClient) {
  client.removeQueries({ queryKey: financeKey, type: "inactive" });
  void client.cancelQueries({ queryKey: financeKey });
  void client.invalidateQueries({ queryKey: financeKey });
}

export const financeKey = ["finance"] as const;
export const spaceFinanceKey = (spaceId: string) =>
  [...financeKey, spaceId] as const;

export const eventKey = (id: string) =>
  [...spaceFinanceKey(id), "events"] as const;
