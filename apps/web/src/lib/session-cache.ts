import type { QueryClient } from "@tanstack/react-query";
import { clearPendingAttempts } from "./pending-attempts";

// A session change must leave no cached data from the previous user.
export async function clearSessionCache(
  queryClient: QueryClient,
): Promise<void> {
  await queryClient.cancelQueries();
  queryClient.clear();
  clearPendingAttempts(queryClient);
}
