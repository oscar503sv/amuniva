import { webcrypto } from "node:crypto";
import { QueryClient } from "@tanstack/react-query";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { clearSessionCache } from "./session-cache";
import { forgetPending, pendingKey } from "./pending-attempts";

const registerSlot = "amuniva:shared-expense-attempt:u1/h1:register";

const payload = {
  description: "Secret rent",
  amountMinor: "123456789",
  payer: "Private Name",
};

describe("pending attempts", () => {
  let client: QueryClient;
  beforeEach(() => {
    client = new QueryClient();
    vi.stubGlobal("crypto", webcrypto);
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("reuses the key after a reload for the same canonical payload", async () => {
    const key = await pendingKey(client, "u1/h1", "register", payload);
    vi.resetModules();
    const reloaded = await import("./pending-attempts");
    const { description, amountMinor, payer } = payload;
    expect(
      await reloaded.pendingKey(new QueryClient(), "u1/h1", "register", {
        payer,
        amountMinor,
        description,
      }),
    ).toBe(key);
    expect(sessionStorage.length).toBe(2);
  });

  it("reuses the key for concurrent attempts with the same payload", async () => {
    const [first, second] = await Promise.all([
      pendingKey(client, "u1/h1", "register", payload),
      pendingKey(client, "u1/h1", "register", payload),
    ]);
    expect(first).toBe(second);
  });

  it("recovers the first unresolved key when switching A → B → A", async () => {
    const first = await pendingKey(client, "u1/h1", "register", { a: 1 });
    expect(await pendingKey(client, "u1/h1", "register", { a: 2 })).not.toBe(
      first,
    );
    expect(await pendingKey(client, "u1/h1", "register", { a: 1 })).toBe(first);
  });

  it("scopes attempts by user, household and target", async () => {
    const base = await pendingKey(client, "u1/h1", "register", payload);
    expect(await pendingKey(client, "u2/h1", "register", payload)).not.toBe(
      base,
    );
    expect(await pendingKey(client, "u1/h2", "register", payload)).not.toBe(
      base,
    );
    expect(
      await pendingKey(client, "u1/h1", "command:x:VOID", payload),
    ).not.toBe(base);
  });

  it("deletes expired entries before replacing them", async () => {
    const remove = vi.spyOn(Storage.prototype, "removeItem");
    const clock = vi.spyOn(Date, "now");
    clock.mockReturnValue(1000);
    const key = await pendingKey(client, "u1/h1", "register", payload);
    clock.mockReturnValue(1000 + 24 * 60 * 60 * 1000);
    expect(
      await pendingKey(new QueryClient(), "u1/h1", "register", payload),
    ).not.toBe(key);
    expect(remove).toHaveBeenCalledWith(registerSlot);
  });

  it("discards invalid JSON and replaces it with a retryable attempt", async () => {
    sessionStorage.setItem(registerSlot, "{invalid");
    const remove = vi.spyOn(Storage.prototype, "removeItem");
    const key = await pendingKey(client, "u1/h1", "register", payload);
    expect(remove).toHaveBeenCalledWith(registerSlot);
    expect(
      await pendingKey(new QueryClient(), "u1/h1", "register", payload),
    ).toBe(key);
  });

  it("forgets the persisted key when the attempt is resolved", async () => {
    const key = await pendingKey(client, "u1/h1", "register", payload);
    forgetPending(client, "u1/h1", "register", key);
    expect(
      await pendingKey(new QueryClient(), "u1/h1", "register", payload),
    ).not.toBe(key);
  });

  it("clears pending keys and the tab salt on logout", async () => {
    sessionStorage.setItem("unrelated", "keep");
    const key = await pendingKey(client, "u1/h1", "register", payload);
    await pendingKey(client, "u1/h2", "command:x:VOID", {});
    await clearSessionCache(client);
    expect(Object.keys(sessionStorage)).toEqual(["unrelated"]);
    expect(await pendingKey(client, "u1/h1", "register", payload)).not.toBe(
      key,
    );
  });

  it("does not persist a signature that completes after logout", async () => {
    const result = pendingKey(client, "u1/h1", "register", payload);
    const rejection = expect(result).rejects.toMatchObject({
      name: "AbortError",
    });
    await clearSessionCache(client);
    await rejection;
    expect(sessionStorage.length).toBe(0);
  });

  it("falls back to memory if sessionStorage throws", async () => {
    const read = vi
      .spyOn(Storage.prototype, "getItem")
      .mockImplementation(() => {
        throw new DOMException("Storage blocked", "SecurityError");
      });
    try {
      const key = await pendingKey(client, "u1/h1", "register", payload);
      expect(await pendingKey(client, "u1/h1", "register", payload)).toBe(key);
      expect(
        await pendingKey(new QueryClient(), "u1/h1", "register", payload),
      ).not.toBe(key);
    } finally {
      read.mockRestore();
    }
    expect(sessionStorage.length).toBe(0);
  });

  it("falls back to memory if the attempt cannot be written", async () => {
    await pendingKey(client, "u1/h1", "register", { a: 1 });
    const write = vi
      .spyOn(Storage.prototype, "setItem")
      .mockImplementation(() => {
        throw new DOMException("Storage full", "QuotaExceededError");
      });
    const key = await pendingKey(client, "u1/h1", "register", payload);
    expect(write).toHaveBeenCalledWith(registerSlot, expect.any(String));
    expect(sessionStorage.getItem(registerSlot)).toBeNull();
    expect(await pendingKey(client, "u1/h1", "register", payload)).toBe(key);
  });

  it("preserves the stored attempt when signing fails temporarily", async () => {
    const key = await pendingKey(client, "u1/h1", "register", payload);
    const entry = sessionStorage.getItem(registerSlot);
    const signer = vi
      .spyOn(crypto.subtle, "sign")
      .mockRejectedValueOnce(new Error("Signing failed"));
    const fallback = await pendingKey(client, "u1/h1", "register", { a: 2 });
    expect(signer).toHaveBeenCalled();
    expect(fallback).not.toBe(key);
    expect(sessionStorage.getItem(registerSlot)).toBe(entry);
    expect(
      await pendingKey(new QueryClient(), "u1/h1", "register", payload),
    ).toBe(key);
  });

  it("writes only a key, HMAC and timestamp alongside the tab salt", async () => {
    const key = await pendingKey(client, "u1/h1", "register", payload);
    const entries = Object.entries(sessionStorage);
    expect(entries).toHaveLength(2);
    expect(entries.map(([, value]) => value)).toContainEqual(
      expect.stringMatching(/^[a-f0-9]{64}$/),
    );
    const stored = entries.find(([, value]) => value.startsWith("{"));
    expect(JSON.parse(stored![1])).toEqual({
      key,
      fingerprint: expect.stringMatching(/^[a-f0-9]{64}$/),
      createdAt: expect.any(Number),
    });
    for (const value of Object.values(payload)) {
      expect(JSON.stringify(entries)).not.toContain(value);
    }
  });
});
