import { QueryClient } from "@tanstack/react-query";
import { beforeEach, describe, expect, it } from "vitest";
import {
  clearPendingAttempts,
  forgetPending,
  pendingKey,
} from "./pending-attempts";

describe("pending attempts", () => {
  let client: QueryClient;
  beforeEach(() => {
    client = new QueryClient();
    localStorage.clear();
    sessionStorage.clear();
  });

  it("reuses the key for the same payload and replaces it when it changes", () => {
    const first = pendingKey(client, "u1/h1", "register", { a: 1 });
    expect(pendingKey(client, "u1/h1", "register", { a: 1 })).toBe(first);
    const second = pendingKey(client, "u1/h1", "register", { a: 2 });
    expect(second).not.toBe(first);
    // The earlier payload is no longer pending.
    expect(pendingKey(client, "u1/h1", "register", { a: 1 })).not.toBe(first);
  });

  it("scopes attempts by user, household and target", () => {
    const base = pendingKey(client, "u1/h1", "register", { a: 1 });
    expect(pendingKey(client, "u2/h1", "register", { a: 1 })).not.toBe(base);
    expect(pendingKey(client, "u1/h2", "register", { a: 1 })).not.toBe(base);
    expect(pendingKey(client, "u1/h1", "command:x:VOID", { a: 1 })).not.toBe(
      base,
    );
  });

  it("forgets after success and clears everything with the session", () => {
    const key = pendingKey(client, "u1/h1", "register", { a: 1 });
    forgetPending(client, "u1/h1", "register");
    expect(pendingKey(client, "u1/h1", "register", { a: 1 })).not.toBe(key);

    const kept = pendingKey(client, "u1/h1", "register", { a: 1 });
    clearPendingAttempts(client);
    expect(pendingKey(client, "u1/h1", "register", { a: 1 })).not.toBe(kept);
  });

  it("never writes to web storage or keeps the payload text", () => {
    pendingKey(client, "u1/h1", "register", { description: "Secret rent" });
    expect(localStorage.length).toBe(0);
    expect(sessionStorage.length).toBe(0);
  });

  it("is isolated per query client", () => {
    const other = new QueryClient();
    const key = pendingKey(client, "u1/h1", "register", { a: 1 });
    expect(pendingKey(other, "u1/h1", "register", { a: 1 })).not.toBe(key);
  });
});
