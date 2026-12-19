import type { QueryClient } from "@tanstack/react-query";

export function invalidateSpaceFinance(client: QueryClient, spaceId: string) {
  return client.invalidateQueries({ queryKey: ["finance", spaceId] });
}
