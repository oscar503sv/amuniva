import type { ApiSchemas } from "@amuniva/api-client";
import type { QueryClient, QueryFilters } from "@tanstack/react-query";
import { clearPendingHousehold } from "./pending-attempts";
import { sharedExpenseKeys } from "./queries/shared-expenses";
import { spacesKey } from "./queries/spaces";

const channelName = "amuniva:revocation";
type Revocation = { spaceId: string | null };

function openChannel() {
  try {
    return typeof BroadcastChannel === "function"
      ? new BroadcastChannel(channelName)
      : undefined;
  } catch {
    return undefined;
  }
}

export function publishRevocation(spaceId: string | null) {
  const message: Revocation = { spaceId };
  const channel = openChannel();
  if (channel) {
    try {
      channel.postMessage(message);
      return;
    } catch {
      // Fall back to storage if the channel is unavailable.
    } finally {
      channel.close();
    }
  }
  try {
    localStorage.setItem(channelName, JSON.stringify(message));
    localStorage.removeItem(channelName);
  } catch {
    // Focus and visibility revalidation also cover unavailable storage.
  }
}

export function listenForRevocation(onEvent: (event: Revocation) => void) {
  function receive(value: unknown) {
    if (typeof value !== "object" || value === null || !("spaceId" in value))
      return;
    const { spaceId } = value;
    if (spaceId === null || (typeof spaceId === "string" && spaceId !== ""))
      onEvent({ spaceId });
  }
  function onStorage(event: StorageEvent) {
    if (event.key !== channelName || !event.newValue) return;
    try {
      receive(JSON.parse(event.newValue));
    } catch {
      // Ignore malformed storage entries.
    }
  }
  const channel = openChannel();
  if (channel) channel.onmessage = (event) => receive(event.data);
  window.addEventListener("storage", onStorage);
  return () => {
    channel?.close();
    window.removeEventListener("storage", onStorage);
  };
}

export async function revokeHousehold(client: QueryClient, spaceId: string) {
  clearPendingHousehold(client, spaceId);
  const householdQueries: QueryFilters = {
    predicate: ({ queryKey }) => queryKey.includes(spaceId),
  };
  const inbox = { queryKey: sharedExpenseKeys.inbox };
  await Promise.all([
    client.cancelQueries(householdQueries),
    client.cancelQueries(inbox),
    client.cancelQueries({ queryKey: spacesKey }),
  ]);
  client.setQueriesData<ApiSchemas["Space"][]>(
    { queryKey: spacesKey },
    (spaces) => spaces?.filter(({ id }) => id !== spaceId),
  );
  client.removeQueries(householdQueries);
  // The aggregate inbox spans spaces. Reset its snapshot and refetch any
  // active observer so the tab immediately drops stale task summaries.
  void client.resetQueries(inbox);
  void client.invalidateQueries({ queryKey: ["personal-household-balances"] });
}
