import { ApiError } from "@amuniva/api-client";
import type { QueryClient } from "@tanstack/react-query";
import { isTransientWriteError } from "./errors";
import { forgetPending, pendingKey } from "./pending-attempts";
import { sessionIdentityQuery } from "./profile";

// Only the canonical request, never the editable form state, identifies a retry.
export async function idempotentWrite<T>(
  client: QueryClient,
  scope: string,
  target: string,
  payload: unknown,
  send: (key: string) => Promise<T>,
  persistence: "tab" | "memory" = "tab",
): Promise<T> {
  const key = await pendingKey(client, scope, target, payload, persistence);
  try {
    const result = await send(key);
    forgetPending(client, scope, target, key);
    return result;
  } catch (error) {
    // Network failures, timeouts, throttling and server errors may follow a commit.
    if (
      error instanceof ApiError &&
      error.status >= 400 &&
      !isTransientWriteError(error)
    ) {
      forgetPending(client, scope, target, key);
    }
    throw error;
  }
}

export async function personalWrite<T>(
  client: QueryClient,
  spaceId: string,
  target: string,
  payload: unknown,
  send: (key: string) => Promise<T>,
): Promise<T> {
  const { userId } =
    client.getQueryData(sessionIdentityQuery.queryKey) ??
    (await client.fetchQuery(sessionIdentityQuery));
  if (!userId) throw new Error("Missing session identity");
  return idempotentWrite(client, `${userId}/${spaceId}`, target, payload, send);
}
