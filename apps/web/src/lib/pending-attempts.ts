import type { QueryClient } from "@tanstack/react-query";

type Attempt = { key: string; fingerprint: string; createdAt: number };

const prefix = "amuniva:shared-expense-attempt:";
const saltKey = `${prefix}salt`;
// Keep the client TTL below the server retention period (7 days).
const ttlMs = 24 * 60 * 60 * 1000;
const householdVersions = new Map<string, number>();
type AttemptsByPayload = Map<string, Attempt>;
let stores = new WeakMap<QueryClient, Map<string, AttemptsByPayload>>();

function storage<T>(operation: (store: Storage) => T): T | undefined {
  try {
    return operation(sessionStorage);
  } catch {
    // Storage access can be disabled or fail when the quota is exhausted.
    return undefined;
  }
}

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
function memoryFingerprint(text: string): string {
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

const entry = (scope: string, target: string) => `${prefix}${scope}:${target}`;

function payloadJson(payload: unknown): string {
  return JSON.stringify(payload, (_, value: unknown) => {
    if (!value || typeof value !== "object" || Array.isArray(value))
      return value;
    const record = value as Record<string, unknown>;
    return Object.fromEntries(
      Object.keys(record)
        .sort()
        .map((key) => [key, record[key]]),
    );
  });
}

function hex(bytes: Uint8Array): string {
  return Array.from(bytes, (byte) => byte.toString(16).padStart(2, "0")).join(
    "",
  );
}

async function signPayload(text: string, salt: string): Promise<string> {
  const encoder = new TextEncoder();
  const key = await crypto.subtle.importKey(
    "raw",
    encoder.encode(salt),
    { name: "HMAC", hash: "SHA-256" },
    false,
    ["sign"],
  );
  const signature = await crypto.subtle.sign("HMAC", key, encoder.encode(text));
  return hex(new Uint8Array(signature));
}

function readAttempt(store: Storage, id: string): Attempt | undefined {
  const raw = store.getItem(id);
  if (raw === null) return;
  try {
    const attempt: Partial<Attempt> | null = JSON.parse(raw);
    if (
      typeof attempt?.key === "string" &&
      typeof attempt.fingerprint === "string" &&
      typeof attempt.createdAt === "number" &&
      Date.now() - attempt.createdAt < ttlMs
    ) {
      return attempt as Attempt;
    }
  } catch {
    // Discard invalid entries as well as expired ones.
  }
  store.removeItem(id);
}

// Keep unresolved payloads separately in memory. Only the latest attempt
// per target is persisted, with the existing signed tab format and TTL.
export async function pendingKey(
  client: QueryClient,
  scope: string,
  target: string,
  payload: unknown,
  persistence: "tab" | "memory" = "tab",
): Promise<string> {
  const session = stores;
  const spaceId = scope.slice(scope.indexOf("/") + 1);
  const householdVersion = householdVersions.get(spaceId);
  const memory = storeOf(client);
  const id = entry(scope, target);
  const text = payloadJson(payload);
  const salt =
    persistence === "tab" &&
    crypto.subtle &&
    storage((store) => {
      const existing = store.getItem(saltKey);
      if (existing) return existing;
      const generated = hex(crypto.getRandomValues(new Uint8Array(32)));
      store.setItem(saltKey, generated);
      return generated;
    });
  const fingerprint = salt
    ? await signPayload(text, salt).catch(() => undefined)
    : undefined;
  if (session !== stores || householdVersion !== householdVersions.get(spaceId))
    throw new DOMException("Attempt scope ended", "AbortError");

  const persisted = fingerprint
    ? storage((store) => readAttempt(store, id))
    : undefined;
  // Older goal uses were scoped by the permanent, single-owner personal
  // space. Adopt that tab's unresolved attempt on the first retry.
  const legacyId = entry(`personal/${spaceId}`, target);
  const legacy =
    fingerprint && !persisted && target.startsWith("goal-use:")
      ? storage((store) => readAttempt(store, legacyId))
      : undefined;
  const memoryHash = memoryFingerprint(text);
  const now = Date.now();
  const attempts = memory.get(id) ?? new Map<string, Attempt>();
  for (const [hash, attempt] of attempts) {
    if (now - attempt.createdAt >= ttlMs) attempts.delete(hash);
  }
  const stored = persisted ?? legacy;
  const matching =
    stored && stored.fingerprint === fingerprint
      ? stored
      : attempts.get(memoryHash);
  const key = matching?.key ?? crypto.randomUUID();
  const createdAt = matching?.createdAt ?? now;
  attempts.set(memoryHash, { key, fingerprint: memoryHash, createdAt });
  memory.set(id, attempts);
  // A failed signature leaves the existing entry intact for a later retry.
  if (fingerprint && (!persisted || matching !== persisted)) {
    storage((store) => {
      if (persisted) store.removeItem(id);
      if (legacy) store.removeItem(legacyId);
      store.setItem(id, JSON.stringify({ key, fingerprint, createdAt }));
    });
  }
  return key;
}

export function forgetPending(
  client: QueryClient,
  scope: string,
  target: string,
  key: string,
) {
  const id = entry(scope, target);
  const memory = stores.get(client);
  const attempts = memory?.get(id);
  if (attempts) {
    for (const [hash, attempt] of attempts) {
      if (attempt.key === key) attempts.delete(hash);
    }
    if (!attempts.size) memory?.delete(id);
  }
  storage((store) => {
    if (readAttempt(store, id)?.key === key) store.removeItem(id);
  });
}

export function clearPendingHousehold(client: QueryClient, spaceId: string) {
  const belongsToHousehold = (key: string) => {
    if (!key.startsWith(prefix)) return false;
    const scope = key.slice(prefix.length).split(":", 1)[0] ?? "";
    return scope.slice(scope.indexOf("/") + 1) === spaceId;
  };
  householdVersions.set(spaceId, (householdVersions.get(spaceId) ?? 0) + 1);
  const memory = stores.get(client);
  for (const key of memory?.keys() ?? []) {
    if (belongsToHousehold(key)) memory?.delete(key);
  }
  storage((store) => {
    for (let index = store.length - 1; index >= 0; index--) {
      const key = store.key(index);
      if (key && belongsToHousehold(key)) store.removeItem(key);
    }
  });
}

export function clearPendingAttempts() {
  householdVersions.clear();
  stores = new WeakMap();
  storage((store) => {
    for (let index = store.length - 1; index >= 0; index--) {
      const key = store.key(index);
      if (key?.startsWith(prefix)) store.removeItem(key);
    }
  });
}
