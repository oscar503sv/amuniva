import type { QueryClient } from "@tanstack/react-query";
import { clearPrivacyOverride } from "./privacy";
import { clearPendingAttempts } from "./pending-attempts";

// A route can outlive its session until React commits the redirect. Keep only
// a generation number per client, never the identity or the profile itself.
const generations = new WeakMap<QueryClient, number>();

export function sessionGeneration(client: QueryClient) {
  return generations.get(client) ?? 0;
}

// A session change must leave no cached data from the previous user.
export async function clearSessionCache(
  queryClient: QueryClient,
): Promise<void> {
  generations.set(queryClient, sessionGeneration(queryClient) + 1);
  clearPrivacyOverride();
  clearPendingAttempts();
  await queryClient.cancelQueries();
  queryClient.clear();
}
