import type { QueryClient } from "@tanstack/react-query";

// Idempotency keys of attempts whose outcome the client may not know (lost
// response, closed dialog). Kept in memory only, per QueryClient, so they die
// with the session; nothing is written to web storage. Only a fingerprint of
// the payload is stored, never the payload or any description text.
type Attempt = { key: string; fingerprint: string };

const stores = new WeakMap<QueryClient, Map<string, Attempt>>();

function storeOf(client: QueryClient) {
  let store = stores.get(client);
  if (!store) {
    store = new Map();
    stores.set(client, store);
  }
  return store;
}

// Non-cryptographic 53-bit hash (cyrb53). A collision only reuses a key for a
// different payload, which the server rejects with IDEMPOTENCY_KEY_REUSED.
function fingerprintOf(payload: unknown): string {
  const text = JSON.stringify(payload);
  let h1 = 0xdeadbeef;
  let h2 = 0x41c6ce57;
  for (let index = 0; index < text.length; index++) {
    const code = text.charCodeAt(index);
    h1 = Math.imul(h1 ^ code, 2654435761);
    h2 = Math.imul(h2 ^ code, 1597334677);
  }
  h1 =
    Math.imul(h1 ^ (h1 >>> 16), 2246822507) ^
    Math.imul(h2 ^ (h2 >>> 13), 3266489909);
  h2 =
    Math.imul(h2 ^ (h2 >>> 16), 2246822507) ^
    Math.imul(h1 ^ (h1 >>> 13), 3266489909);
  return `${text.length}:${(h2 >>> 0).toString(16)}${(h1 >>> 0).toString(16)}`;
}

const entry = (scope: string, target: string) => `${scope}\u0000${target}`;

/**
 * Returns the key of the pending attempt for `target` when the payload is
 * unchanged, or starts a new attempt with a fresh key.
 * `scope` must identify the session user and the household.
 */
export function pendingKey(
  client: QueryClient,
  scope: string,
  target: string,
  payload: unknown,
): string {
  const store = storeOf(client);
  const id = entry(scope, target);
  const fingerprint = fingerprintOf(payload);
  const current = store.get(id);
  if (current?.fingerprint === fingerprint) return current.key;
  const attempt = { key: crypto.randomUUID(), fingerprint };
  store.set(id, attempt);
  return attempt.key;
}

export function forgetPending(
  client: QueryClient,
  scope: string,
  target: string,
) {
  storeOf(client).delete(entry(scope, target));
}

export function clearPendingAttempts(client: QueryClient) {
  stores.delete(client);
}
