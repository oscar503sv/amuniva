import type { QueryClient } from "@tanstack/react-query";
import { clearPrivacyOverride } from "./privacy";
import { clearPendingAttempts } from "./pending-attempts";

// A session change must leave no cached data from the previous user.
export async function clearSessionCache(
  queryClient: QueryClient,
): Promise<void> {
  clearPrivacyOverride();
  clearPendingAttempts();
  await queryClient.cancelQueries();
  queryClient.clear();
}
