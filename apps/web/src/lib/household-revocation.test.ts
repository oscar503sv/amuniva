import { setTestFetch } from "../features/movement-form/test-request";
import type { ApiSchemas } from "@amuniva/api-client";
import { QueryClient, QueryObserver } from "@tanstack/react-query";
import { afterEach, describe, expect, it, vi } from "vitest";
import { watchHouseholdAccess } from "./household-revocation";
import { sessionIdentityQuery } from "./profile";
import { sharedExpenseKeys } from "./queries/shared-expenses";
import { spacesKey } from "./queries/spaces";

const actor = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a2";
const home = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a0";
const session = (userId = actor) => ({
  userId,
  expiresAt: "2027-01-01T00:00:00Z",
});
const household: ApiSchemas["Space"] = {
  id: home,
  name: "Fixture",
  role: "MEMBER",
  kind: "HOUSEHOLD",
  currencyCode: "USD",
};

function signal(spaceId: string | null) {
  window.dispatchEvent(
    new StorageEvent("storage", {
      key: "amuniva:revocation",
      newValue: JSON.stringify({ spaceId }),
    }),
  );
}

afterEach(() => {
  vi.useRealTimers();
});

function fixture() {
  const client = new QueryClient();
  client.setQueryData(sessionIdentityQuery.queryKey, session());
  client.setQueryData(spacesKey, [household]);
  const householdLost = vi.fn();
  const sessionLost = vi.fn();
  const stop = watchHouseholdAccess(client, householdLost, sessionLost);
  return { client, householdLost, sessionLost, stop };
}

describe("household access verification", () => {
  it("limits spaced signals and runs a trailing verification for each type", async () => {
    vi.useFakeTimers();
    const { client, householdLost, sessionLost, stop } = fixture();
    const fetchSpaces = vi.fn(async () => [household]);
    const observer = new QueryObserver(client, {
      queryKey: spacesKey,
      queryFn: fetchSpaces,
      staleTime: Infinity,
    });
    const unsubscribe = observer.subscribe(() => undefined);
    const fetchSession = vi.fn(async () => Response.json(session()));
    setTestFetch(fetchSession);
    try {
      for (let index = 0; index < 100; index += 1) {
        signal(home);
        signal(null);
        await vi.advanceTimersByTimeAsync(50);
      }
      expect(fetchSpaces.mock.calls.length).toBeLessThanOrEqual(5);
      expect(fetchSession.mock.calls.length).toBeLessThanOrEqual(5);
      signal(home);
      signal(null);
      await vi.advanceTimersByTimeAsync(120);
      const currentSpaces = fetchSpaces.mock.calls.length;
      const currentSession = fetchSession.mock.calls.length;
      signal(home);
      signal(null);
      await vi.advanceTimersByTimeAsync(1250);
      expect(fetchSpaces).toHaveBeenCalledTimes(currentSpaces + 1);
      expect(fetchSession).toHaveBeenCalledTimes(currentSession + 1);
      expect(householdLost).not.toHaveBeenCalled();
      expect(sessionLost).not.toHaveBeenCalled();
    } finally {
      stop();
      unsubscribe();
      client.clear();
    }
  });

  it("treats a different server user ID as loss of the cached session", async () => {
    vi.useFakeTimers();
    const { client, sessionLost, stop } = fixture();
    client.removeQueries({ queryKey: sessionIdentityQuery.queryKey });
    setTestFetch(async () => Response.json(session(home)));
    try {
      signal(null);
      await vi.advanceTimersByTimeAsync(0);
      expect(sessionLost).toHaveBeenCalledOnce();
    } finally {
      stop();
      client.clear();
    }
  });

  it("removes a revoked query recreated while an observer is still mounted", () => {
    const { client, stop } = fixture();
    const key = sharedExpenseKeys.detail(home, actor);
    try {
      client.setQueryData(spacesKey, []);
      const observer = new QueryObserver(client, {
        queryKey: key,
        initialData: "household fixture",
        enabled: false,
      });
      const detach = observer.subscribe(() => undefined);
      expect(client.getQueryData(key)).toBe("household fixture");
      detach();
      expect(client.getQueryState(key)).toBeUndefined();
    } finally {
      stop();
      client.clear();
    }
  });
});
