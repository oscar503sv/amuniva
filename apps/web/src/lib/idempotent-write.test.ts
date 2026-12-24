import { webcrypto } from "node:crypto";
import { ApiError } from "@amuniva/api-client";
import { QueryClient } from "@tanstack/react-query";
import { beforeEach, expect, it, vi } from "vitest";
import { idempotentWrite, personalWrite } from "./idempotent-write";
import { pendingKey } from "./pending-attempts";
import { sessionIdentityQuery } from "./profile";

const body = {
  amount: "12.30",
  accountId: "source",
  effectiveDate: "2026-12-01",
};
function submit(userId = "owner", spaceId = "personal", payload = body) {
  const client = new QueryClient();
  client.setQueryData(sessionIdentityQuery.queryKey, {
    legalVersion: "2026-12-24",
    preferredLocale: "es" as const,
    legalAcceptanceRequired: false,
    userId,
    expiresAt: "2027-01-01T00:00:00Z",
  });
  return (send: (key: string) => Promise<string>) =>
    personalWrite(client, spaceId, "movement:EXPENSE", payload, send);
}

beforeEach(() => {
  vi.stubGlobal("crypto", webcrypto);
});

it.each([408, 429, 500, 503, 504] as const)(
  "keeps the key after HTTP %i, then forgets it after success",
  async (status) => {
    const send = vi
      .fn(async (key: string) => key)
      .mockRejectedValueOnce(new ApiError(new Response(null, { status })));
    await expect(submit()(send)).rejects.toMatchObject({ status });
    const key = await submit()(send);
    expect(key).toBe(send.mock.calls[0]![0]);
    expect(await submit()(send)).not.toBe(key);
  },
);

it.each([400, 409, 422])(
  "starts a new attempt after HTTP %i for the same payload",
  async (status) => {
    const send = vi
      .fn(async (key: string) => key)
      .mockRejectedValueOnce(new ApiError(new Response(null, { status })));
    await expect(submit()(send)).rejects.toMatchObject({ status });
    expect(await submit()(send)).not.toBe(send.mock.calls[0]![0]);
  },
);

it("scopes a timed out write by actor, space and canonical request", async () => {
  const send = vi
    .fn(async (key: string) => key)
    .mockRejectedValueOnce(new DOMException("Timeout", "TimeoutError"));
  await expect(submit()(send)).rejects.toMatchObject({ name: "TimeoutError" });
  const key = send.mock.calls[0]![0];
  expect(await submit("other")(send)).not.toBe(key);
  expect(await submit("owner", "other")(send)).not.toBe(key);
  expect(await submit()(send)).toBe(key);
});

it.each([
  { amount: "12.31" },
  { accountId: "another" },
  { effectiveDate: "2026-12-02" },
])("changes the key when the request changes by %o", async (change) => {
  const send = vi
    .fn(async (key: string) => key)
    .mockRejectedValueOnce(new TypeError("offline"));
  await expect(submit()(send)).rejects.toThrow("offline");
  expect(
    await submit("owner", "personal", { ...body, ...change })(send),
  ).not.toBe(send.mock.calls[0]![0]);
});

it("adopts an unresolved goal use from before the user-scoped upgrade only once", async () => {
  const target = "goal-use:trip";
  const previous = await pendingKey(
    new QueryClient(),
    "personal/space",
    target,
    body,
  );
  const client = new QueryClient();
  client.setQueryData(sessionIdentityQuery.queryKey, {
    legalVersion: "2026-12-24",
    preferredLocale: "es" as const,
    legalAcceptanceRequired: false,
    userId: "owner",
    expiresAt: "2027-01-01T00:00:00Z",
  });
  const replay = () =>
    personalWrite(client, "space", target, body, async (key) => key);
  expect(await replay()).toBe(previous);
  expect(await replay()).not.toBe(previous);
});

it.each(["tab", "memory"] as const)(
  "replays a committed expense after another transient failure (%s)",
  async (persistence) => {
    const client = new QueryClient();
    const committed = new Map<string, string>();
    const send = vi.fn(async (key: string) => {
      if (committed.has(key)) return committed.get(key);
      if (committed.size === 0) {
        committed.set(key, "original");
        throw new TypeError("response lost");
      }
      throw new ApiError(new Response(null, { status: 503 }));
    });
    const write = (payload: unknown) =>
      idempotentWrite(
        client,
        "actor/home",
        "register",
        payload,
        send,
        persistence,
      );
    await expect(
      write({ description: "Dinner", totalMinor: "1200" }),
    ).rejects.toThrow("response lost");
    await expect(
      write({ description: "Lunch", totalMinor: "1200" }),
    ).rejects.toMatchObject({ status: 503 });
    await expect(
      write({ totalMinor: "1200", description: "Dinner" }),
    ).resolves.toBe("original");
    const [first, second, replay] = send.mock.calls.map(([key]) => key);
    expect(replay).toBe(first);
    expect(second).not.toBe(first);
    expect(
      await pendingKey(
        client,
        "actor/home",
        "register",
        { description: "Lunch", totalMinor: "1200" },
        persistence,
      ),
    ).toBe(second);
    expect(
      await pendingKey(
        client,
        "actor/home",
        "register",
        { description: "Dinner", totalMinor: "1200" },
        persistence,
      ),
    ).not.toBe(first);
  },
);
