import { setTestFetch } from "../features/movement-form/test-request";
import type { ApiSchemas } from "@amuniva/api-client";
import { QueryClient, QueryObserver } from "@tanstack/react-query";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  publishRevocation,
  revokeHousehold,
  watchHouseholdAccess,
} from "./household-revocation";
import {
  profileKey,
  sessionIdentityQuery,
  sessionRequestSignal,
} from "./profile";
import { homeGoalsKey } from "./queries/household-goals";
import { accountsKey } from "./queries/accounts";
import { sharedExpenseKeys } from "./queries/shared-expenses";
import { spacePlanKey } from "./queries/plan";
import { spacesKey } from "./queries/spaces";

const actor = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a2";
const home = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a0";
const session = (userId = actor) => ({
  userId,
  legalVersion: "2026-12-24" as const,
  preferredLocale: "es" as const,
  legalAcceptanceRequired: false,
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

function disableNativeSignalCombination() {
  const original = Object.getOwnPropertyDescriptor(AbortSignal, "any");
  Object.defineProperty(AbortSignal, "any", {
    value: undefined,
    configurable: true,
  });
  return () => {
    if (original) Object.defineProperty(AbortSignal, "any", original);
    else Reflect.deleteProperty(AbortSignal, "any");
  };
}

function waitForAbort({ signal }: Request) {
  return new Promise<Response>((_, reject) =>
    signal.addEventListener("abort", () => reject(signal.reason), {
      once: true,
    }),
  );
}

afterEach(() => {
  vi.useRealTimers();
});

function fixture(seedSession = true) {
  const client = new QueryClient();
  if (seedSession)
    client.setQueryData(sessionIdentityQuery.queryKey, session());
  client.setQueryData(spacesKey, [household]);
  const householdLost = vi.fn();
  const sessionLost = vi.fn();
  const stop = watchHouseholdAccess(client, householdLost, sessionLost);
  return { client, householdLost, sessionLost, stop };
}

describe("household access verification", () => {
  it("drops shared goals and private sources and expires available balances on exit", async () => {
    const client = new QueryClient();
    const personal = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a1";
    const sources = ["finance", personal, "household-earmarks"];
    client.setQueryData(spacesKey, [household]);
    client.setQueryData(homeGoalsKey(home), [{ name: "Trip" }]);
    client.setQueryData(sources, [{ accountId: "private" }]);
    client.setQueryData(accountsKey(personal), [{ available: "1.00" }]);
    await revokeHousehold(client, home);
    expect(client.getQueryData(homeGoalsKey(home))).toBeUndefined();
    expect(client.getQueryData(sources)).toBeUndefined();
    expect(client.getQueryState(accountsKey(personal))?.isInvalidated).toBe(
      true,
    );
    client.clear();
  });

  it("drops only the household plan when leaving with cached plan data", async () => {
    const client = new QueryClient();
    const personal = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a1";
    client.setQueryData(spacesKey, [household]);
    client.setQueryData(spacePlanKey(home), { name: "PLUS" });
    client.setQueryData(spacePlanKey(personal), { name: "FREE" });
    await revokeHousehold(client, home);
    expect(client.getQueryData(spacesKey)).toEqual([]);
    expect(client.getQueryData(spacePlanKey(home))).toBeUndefined();
    expect(client.getQueryData(spacePlanKey(personal))).toEqual({
      name: "FREE",
    });
  });

  it("revalidates the other tab without redirecting the tab confirming deletion", async () => {
    const channels = new Set<Channel>();
    class Channel {
      onmessage?: (event: { data: unknown }) => void;
      constructor() {
        channels.add(this);
      }
      postMessage(data: unknown) {
        for (const channel of channels)
          if (channel !== this) channel.onmessage?.({ data });
      }
      close() {
        channels.delete(this);
      }
    }
    vi.stubGlobal("BroadcastChannel", Channel);
    const sender = fixture();
    const other = fixture();
    const fetchSession = vi.fn(async () => new Response(null, { status: 401 }));
    setTestFetch(fetchSession);
    try {
      publishRevocation(null, sender.client);
      await vi.waitFor(() => expect(other.sessionLost).toHaveBeenCalledOnce());
      expect(fetchSession).toHaveBeenCalledOnce();
      expect(sender.sessionLost).not.toHaveBeenCalled();
      expect(channels.size).toBe(2);
    } finally {
      sender.stop();
      other.stop();
      vi.unstubAllGlobals();
    }
    expect(channels.size).toBe(0);
  });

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

  it("groups focus and visibility changes from the same tab activation", async () => {
    vi.useFakeTimers();
    const { client, stop } = fixture();
    const read = vi.fn(async () => Response.json(session()));
    setTestFetch(read);
    try {
      document.dispatchEvent(new Event("visibilitychange"));
      await vi.advanceTimersByTimeAsync(20);
      window.dispatchEvent(new Event("focus"));
      await vi.advanceTimersByTimeAsync(2000);
      expect(read).toHaveBeenCalledOnce();
    } finally {
      stop();
      client.clear();
    }
  });

  it.each(["server", "network"])(
    "preserves a known session on a %s failure and does not reemit the signal",
    async (failureKind) => {
      vi.useFakeTimers();
      const { client, sessionLost, stop } = fixture();
      const storage = vi.spyOn(Storage.prototype, "setItem");
      const channel =
        typeof BroadcastChannel === "function"
          ? vi.spyOn(BroadcastChannel.prototype, "postMessage")
          : undefined;
      const read = vi.fn(async () => {
        if (failureKind === "network") throw new TypeError("offline fixture");
        return new Response(null, { status: 503 });
      });
      setTestFetch(read);
      try {
        signal(null);
        await vi.advanceTimersByTimeAsync(0);
        expect(read).toHaveBeenCalledOnce();
        expect(sessionLost).not.toHaveBeenCalled();
        expect(storage).not.toHaveBeenCalled();
        if (channel) expect(channel).not.toHaveBeenCalled();
      } finally {
        channel?.mockRestore();
        storage.mockRestore();
        stop();
        client.clear();
      }
    },
  );

  it("checks again after a spaces request already in flight has completed", async () => {
    vi.useFakeTimers();
    const { client, householdLost, stop } = fixture();
    let finish: ((value: ApiSchemas["Space"][]) => void) | undefined;
    const fetchSpaces = vi
      .fn()
      .mockImplementationOnce(
        () =>
          new Promise((resolve) => {
            finish = resolve;
          }),
      )
      .mockResolvedValue([]);
    const observer = new QueryObserver(client, {
      queryKey: spacesKey,
      queryFn: fetchSpaces,
      staleTime: Infinity,
    });
    const unsubscribe = observer.subscribe(() => undefined);
    try {
      void observer.refetch();
      signal(home);
      expect(fetchSpaces).toHaveBeenCalledTimes(1);
      finish?.([household]);
      await vi.advanceTimersByTimeAsync(0);
      expect(fetchSpaces).toHaveBeenCalledTimes(2);
      expect(householdLost).toHaveBeenCalledWith(home);
    } finally {
      stop();
      unsubscribe();
      client.clear();
    }
  });

  it("clears the pending visibility timer when the watcher stops", async () => {
    vi.useFakeTimers();
    const { client, stop } = fixture();
    const fetchSession = vi.fn(async () => Response.json(session()));
    setTestFetch(fetchSession);
    try {
      document.dispatchEvent(new Event("visibilitychange"));
      stop();
      await vi.advanceTimersByTimeAsync(1500);
      expect(fetchSession).not.toHaveBeenCalled();
    } finally {
      stop();
      client.clear();
    }
  });

  it("allows another verification after the first reaches its timeout", async () => {
    vi.useFakeTimers();
    const { client, sessionLost, stop } = fixture();
    const deadline = new AbortController();
    const timeout = vi
      .spyOn(AbortSignal, "timeout")
      .mockReturnValueOnce(deadline.signal);
    const read = vi.fn(async (input: RequestInfo | URL) => {
      if (read.mock.calls.length > 1) return Response.json(session());
      return waitForAbort(input as Request);
    });
    setTestFetch(read);
    try {
      signal(null);
      await vi.advanceTimersByTimeAsync(0);
      expect(read).toHaveBeenCalledOnce();
      signal(null);
      deadline.abort();
      await vi.advanceTimersByTimeAsync(1250);
      expect(timeout).toHaveBeenCalledWith(10_000);
      expect(read).toHaveBeenCalledTimes(2);
      expect(sessionLost).not.toHaveBeenCalled();
    } finally {
      timeout.mockRestore();
      stop();
      client.clear();
    }
  });

  it("retries after a baseline network abort and a subsequent session 503", async () => {
    vi.useFakeTimers();
    const read = vi
      .fn()
      .mockRejectedValueOnce(
        new DOMException("Connection closed", "AbortError"),
      )
      .mockResolvedValueOnce(new Response(null, { status: 503 }))
      .mockResolvedValueOnce(Response.json(session()))
      .mockResolvedValueOnce(Response.json({ email: "cached@example.test" }));
    setTestFetch(read);
    const { client, sessionLost, stop } = fixture(false);
    client.setQueryData(profileKey, { email: "cached@example.test" });
    try {
      await vi.advanceTimersByTimeAsync(0);
      expect(
        client.getQueryState(sessionIdentityQuery.queryKey)?.error,
      ).toMatchObject({
        name: "AbortError",
      });
      signal(null);
      await vi.advanceTimersByTimeAsync(0);
      expect(read).toHaveBeenCalledTimes(2);
      expect(sessionLost).not.toHaveBeenCalled();
      expect(client.getQueryData(profileKey)).toEqual({
        email: "cached@example.test",
      });
      signal(null);
      await vi.advanceTimersByTimeAsync(1250);
      expect(read).toHaveBeenCalledTimes(4);
      expect(client.getQueryData(sessionIdentityQuery.queryKey)).toEqual(
        session(),
      );
    } finally {
      stop();
      client.clear();
    }
  });

  it.each(["baseline", "profile"] as const)(
    "aborts a stalled %s after 10 seconds without dropping the session",
    async (stalled) => {
      vi.useFakeTimers();
      // Exercise the timer fallback even when this runtime has AbortSignal.any.
      const restoreAny = disableNativeSignalCombination();
      let request: Request | undefined;
      const read = vi.fn(async (input: RequestInfo | URL) => {
        if (stalled === "profile") {
          if (read.mock.calls.length === 1)
            return new Response(null, { status: 503 });
          if (read.mock.calls.length === 2) return Response.json(session());
        }
        request = input as Request;
        return waitForAbort(request);
      });
      setTestFetch(read);
      const { client, sessionLost, stop } = fixture(false);
      client.setQueryData(profileKey, { email: "cached@example.test" });
      try {
        if (stalled === "profile") signal(null);
        await vi.advanceTimersByTimeAsync(9999);
        expect(request?.url).toMatch(
          stalled === "baseline" ? /\/auth\/session$/ : /\/me\/profile$/,
        );
        expect(request?.signal.aborted).toBe(false);
        await vi.advanceTimersByTimeAsync(1);
        expect(request?.signal.reason).toMatchObject({ name: "TimeoutError" });
        expect(sessionLost).not.toHaveBeenCalled();
        expect(
          client.getQueryData(sessionIdentityQuery.queryKey),
        ).toBeUndefined();
      } finally {
        stop();
        client.clear();
        restoreAny();
      }
    },
  );

  it.each(["native", "fallback"] as const)(
    "aborts an in-flight verification when the watcher stops (%s)",
    async (mode) => {
      vi.useFakeTimers();
      const restoreAny =
        mode === "fallback" ? disableNativeSignalCombination() : undefined;
      let request: Request | undefined;
      setTestFetch(async (input) => {
        request = input as Request;
        return waitForAbort(request);
      });
      const { client, sessionLost, stop } = fixture();
      try {
        signal(null);
        await vi.advanceTimersByTimeAsync(0);
        expect(request?.signal.aborted).toBe(false);
        stop();
        expect(request?.signal.reason).toMatchObject({ name: "AbortError" });
        client.clear();
        expect(vi.getTimerCount()).toBe(0);
        await vi.advanceTimersByTimeAsync(2000);
        expect(sessionLost).not.toHaveBeenCalled();
      } finally {
        stop();
        client.clear();
        restoreAny?.();
      }
    },
  );

  it("preserves the caller's exact abort reason with the fallback", () => {
    vi.useFakeTimers();
    const restoreAny = disableNativeSignalCombination();
    try {
      const caller = new AbortController();
      const combined = sessionRequestSignal(caller.signal);
      const reason = new Error("Caller stopped verification");
      caller.abort(reason);
      expect(combined.reason).toBe(reason);
      expect(vi.getTimerCount()).toBe(0);
    } finally {
      restoreAny();
    }
  });

  it("adopts the live identity when the cached profile already belongs to the new user", async () => {
    vi.useFakeTimers();
    const profile = { email: "new@example.test" };
    const read = vi
      .fn()
      .mockResolvedValueOnce(new Response(null, { status: 503 }))
      .mockResolvedValueOnce(Response.json(session(home)))
      .mockResolvedValueOnce(Response.json(profile));
    setTestFetch(read);
    const { client, sessionLost, stop } = fixture(false);
    client.setQueryData(profileKey, profile);
    try {
      signal(null);
      await vi.advanceTimersByTimeAsync(0);
      expect(read).toHaveBeenCalledTimes(3);
      expect(client.getQueryData(sessionIdentityQuery.queryKey)).toEqual(
        session(home),
      );
      expect(sessionLost).not.toHaveBeenCalled();
    } finally {
      stop();
      client.clear();
    }
  });

  it("cancels a pending trailing check when the watcher stops", async () => {
    vi.useFakeTimers();
    const { client, stop } = fixture();
    const fetchSession = vi.fn(async () => Response.json(session()));
    setTestFetch(fetchSession);
    try {
      signal(null);
      await vi.advanceTimersByTimeAsync(0);
      signal(null);
      expect(vi.getTimerCount()).toBeGreaterThan(0);
      stop();
      await vi.advanceTimersByTimeAsync(2000);
      expect(fetchSession).toHaveBeenCalledOnce();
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
