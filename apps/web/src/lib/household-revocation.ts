import { personalBalancesKey } from "./queries/settlements";
import {
  profileKey,
  sessionIdentityQuery,
  sessionRequestSignal,
} from "./profile";
import { apiClient } from "@amuniva/api-client";
import { errorStatus } from "./errors";
import { householdMembersKey } from "./queries/household-members";
import type { ApiSchemas } from "@amuniva/api-client";
import type { QueryClient, QueryFilters } from "@tanstack/react-query";
import { clearPendingHousehold } from "./pending-attempts";
import { sharedExpenseKeys } from "./queries/shared-expenses";
import { spacePlanKey } from "./queries/plan";
import { spacesKey } from "./queries/spaces";

const uuid = /^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i;
const channelName = "amuniva:revocation";
// BroadcastChannel excludes only the sending object. Reuse the active
// listener when the sender handles its own session transition.
const listeners = new WeakMap<QueryClient, BroadcastChannel>();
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

export function publishRevocation(
  spaceId: string | null,
  sender?: QueryClient,
) {
  const message: Revocation = { spaceId };
  const listener = sender && listeners.get(sender);
  const channel = listener ?? openChannel();
  if (channel) {
    try {
      channel.postMessage(message);
      return;
    } catch {
      // Fall back to storage if the channel is unavailable.
    } finally {
      if (!listener) channel.close();
    }
  }
  try {
    localStorage.setItem(channelName, JSON.stringify(message));
    localStorage.removeItem(channelName);
  } catch {
    // Focus and visibility revalidation also cover unavailable storage.
  }
}

function listenForRevocation(
  client: QueryClient,
  onEvent: (event: Revocation) => void,
) {
  function receive(value: unknown) {
    if (typeof value !== "object" || value === null || !("spaceId" in value))
      return;
    const { spaceId } = value;
    if (spaceId === null || (typeof spaceId === "string" && uuid.test(spaceId)))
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
  if (channel) {
    listeners.set(client, channel);
    channel.onmessage = (event) => receive(event.data);
  }
  window.addEventListener("storage", onStorage);
  return () => {
    if (listeners.get(client) === channel) listeners.delete(client);
    channel?.close();
    window.removeEventListener("storage", onStorage);
  };
}

function householdKeys(spaceId: string) {
  return [
    spacePlanKey(spaceId),
    sharedExpenseKeys.household(spaceId),
    [...householdMembersKey, spaceId],
    ["household-invitations", spaceId],
    ["household-settlements", spaceId],
    ["finance", spaceId],
  ];
}

const verificationCooldown = 1250;

// Coalesce signals during the cooldown and while verification is in flight.
// A trailing verification still observes changes that happened during the burst.
function throttleVerification(verify: () => Promise<unknown>) {
  let lastStarted = -Infinity;
  let pending = false;
  let running = false;
  let stopped = false;
  let timer: ReturnType<typeof setTimeout> | undefined;

  function flush() {
    if (stopped || !pending || running || timer !== undefined) return;
    const delay = lastStarted + verificationCooldown - Date.now();
    if (delay > 0) {
      timer = setTimeout(() => {
        timer = undefined;
        flush();
      }, delay);
      return;
    }
    pending = false;
    running = true;
    lastStarted = Date.now();
    void verify()
      .catch(() => undefined)
      .finally(() => {
        running = false;
        flush();
      });
  }
  return {
    request() {
      pending = true;
      flush();
    },
    stop() {
      stopped = true;
      clearTimeout(timer);
    },
  };
}

export function watchHouseholdAccess(
  client: QueryClient,
  onHouseholdLost: (spaceId: string) => void,
  onSessionLost: () => void,
) {
  let active = true;
  const lifecycle = new AbortController();
  let userId = client.getQueryData(sessionIdentityQuery.queryKey)?.userId;
  const baseline = client
    .fetchQuery(sessionIdentityQuery)
    .then((session) => {
      userId ??= session.userId;
    })
    .catch(() => undefined);
  const knownHouseholds = () =>
    new Set(
      client
        .getQueryData<ApiSchemas["Space"][]>(spacesKey)
        ?.filter(({ kind }) => kind === "HOUSEHOLD")
        .map(({ id }) => id),
    );
  let known = knownHouseholds();
  const revoked = new Set<string>();
  const matchesHousehold = (queryKey: readonly unknown[], id: string) =>
    householdKeys(id).some(
      ([key, spaceId]) => queryKey[0] === key && queryKey[1] === spaceId,
    );
  const revalidateSpaces = throttleVerification(async () => {
    const wasFetching = client.isFetching({ queryKey: spacesKey }) > 0;
    const refresh = () =>
      client.invalidateQueries(
        { queryKey: spacesKey },
        { cancelRefetch: false },
      );
    await refresh();
    if (active && wasFetching) await refresh();
  });
  const revalidateSession = throttleVerification(async () => {
    await baseline;
    if (!active) return;
    const signal = sessionRequestSignal(lifecycle.signal);
    const { response, data } = await apiClient.GET("/api/v1/auth/session", {
      signal,
    });
    if (!active) return;
    if (response.status === 401) {
      onSessionLost();
      return;
    }
    if (!data) return;
    const cachedIdentity = client.getQueryData(sessionIdentityQuery.queryKey);
    if (userId && userId !== data.userId) {
      onSessionLost();
      return;
    }
    if (!userId) {
      // A late identity query may already have used the new cookie.
      // Verify it against the profile that belongs to this page first.
      // If the cached profile has already switched accounts, this comparison
      // cannot detect the preceding account change.
      const cachedEmail =
        client.getQueryData<ApiSchemas["Profile"]>(profileKey)?.email;
      const fresh = await apiClient.GET("/api/v1/me/profile", {
        cache: "no-store",
        signal,
      });
      if (!active) return;
      if (
        fresh.response.status === 401 ||
        (fresh.data && fresh.data.email !== cachedEmail)
      ) {
        onSessionLost();
        return;
      }
      if (!fresh.data) return;
      userId = data.userId;
    }
    if (cachedIdentity?.userId !== data.userId)
      client.setQueryData(sessionIdentityQuery.queryKey, data);
  });
  const unsubscribe = client.getQueryCache().subscribe((event) => {
    const { queryKey } = event.query;
    // A mounted observer can recreate a removed query before React commits
    // the membership change. Drop it again when the observer detaches.
    if (
      event.type === "observerRemoved" &&
      event.query.getObserversCount() === 0 &&
      [...revoked].some((id) => matchesHousehold(queryKey, id))
    ) {
      client.removeQueries({ queryKey, exact: true });
      return;
    }
    if (event.type !== "updated") return;
    if (
      event.action.type === "success" &&
      queryKey.length === 1 &&
      queryKey[0] === spacesKey[0]
    ) {
      const previous = known;
      known = knownHouseholds();
      for (const id of known) revoked.delete(id);
      for (const id of previous) {
        if (known.has(id)) continue;
        revoked.add(id);
        if (!event.action.manual) onHouseholdLost(id);
      }
      return;
    }
    if (event.action.type !== "error") return;
    const status = errorStatus(event.action.error);
    if (status !== 403 && status !== 404) return;
    if ([...known].some((id) => matchesHousehold(queryKey, id)))
      revalidateSpaces.request();
  });
  const unlisten = listenForRevocation(client, ({ spaceId }) => {
    if (spaceId !== null) {
      if (known.has(spaceId)) revalidateSpaces.request();
      return;
    }
    revalidateSession.request();
  });
  let visibilityTimer: ReturnType<typeof setTimeout> | undefined;
  function revalidateVisibleSession() {
    if (document.visibilityState !== "visible" || visibilityTimer !== undefined)
      return;
    visibilityTimer = setTimeout(() => {
      visibilityTimer = undefined;
      if (document.visibilityState === "visible") revalidateSession.request();
    }, 75);
  }
  window.addEventListener("focus", revalidateVisibleSession);
  document.addEventListener("visibilitychange", revalidateVisibleSession);
  return () => {
    active = false;
    lifecycle.abort();
    clearTimeout(visibilityTimer);
    window.removeEventListener("focus", revalidateVisibleSession);
    document.removeEventListener("visibilitychange", revalidateVisibleSession);
    revalidateSpaces.stop();
    revalidateSession.stop();
    unsubscribe();
    unlisten();
  };
}

export async function revokeHousehold(client: QueryClient, spaceId: string) {
  clearPendingHousehold(client, spaceId);
  const householdQueries: QueryFilters[] = householdKeys(spaceId).map(
    (queryKey) => ({ queryKey }),
  );
  const inbox = { queryKey: sharedExpenseKeys.inbox };
  await Promise.all([
    ...householdQueries.map((filter) => client.cancelQueries(filter)),
    client.cancelQueries(inbox),
    client.cancelQueries({ queryKey: spacesKey }),
  ]);
  client.setQueriesData<ApiSchemas["Space"][]>(
    { queryKey: spacesKey },
    (spaces) => spaces?.filter(({ id }) => id !== spaceId),
  );
  for (const filter of householdQueries) client.removeQueries(filter);
  // The aggregate inbox spans spaces. Reset its snapshot and refetch any
  // active observer so the tab immediately drops stale task summaries.
  void client.resetQueries(inbox);
  void client.resetQueries({
    predicate: ({ queryKey }) =>
      queryKey[0] === "finance" && queryKey[2] === "household-earmarks",
  });
  void client.invalidateQueries({
    predicate: ({ queryKey }) =>
      queryKey[0] === "finance" && queryKey[2] === "accounts",
  });
  void client.invalidateQueries({ queryKey: personalBalancesKey });
}
