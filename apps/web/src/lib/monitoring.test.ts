import type { ErrorEvent, EventHint } from "@sentry/browser";
import { describe, expect, it } from "vitest";
import { ApiError } from "./api";
import { beforeBreadcrumb, beforeSend } from "./monitoring";

const config = {
  dsn: "https://public@monitor.example.test/42",
  environment: "test",
  release: "abc",
};
const secret =
  "Ana person@example.test 8123.45 #token=PRIVATE account-note session=PRIVATE 192.0.2.1";
const filter = beforeSend(config, () => "/app/accounts/$accountId");

describe("monitoring", () => {
  it("reconstructs only technical metadata, even with hostile SDK fields and frames", () => {
    const event: ErrorEvent = {
      type: undefined,
      message: secret,
      transaction: secret,
      release: secret,
      environment: secret,
      user: { id: secret, email: secret, ip_address: secret },
      request: {
        url: "/login?q=" + secret,
        headers: { Authorization: secret, Cookie: secret },
        data: secret,
      },
      extra: { response: secret },
      contexts: { browser: { name: secret } },
      tags: { account: secret },
      breadcrumbs: ["console", "ui.click", "fetch"].map((category) => ({
        category,
        message: secret,
        data: { body: secret },
      })),
      exception: {
        values: [
          {
            type: secret,
            value: secret,
            stacktrace: {
              frames: [
                {
                  filename: location.origin + "/assets/private.js?" + secret,
                  function: secret,
                  vars: { secret },
                  lineno: 1,
                  colno: 25,
                },
                {
                  filename: "https://external.test/" + secret,
                  lineno: 2,
                  colno: 5,
                },
              ],
            },
          },
        ],
      },
      sdkProcessingMetadata: { private: secret },
    };
    const hint: EventHint = {
      originalException: new Error(secret),
      attachments: [{ filename: secret, data: secret }],
    };
    const result = filter(event, hint);
    expect(result).toMatchObject({
      transaction: "/app/accounts/$accountId",
      release: "abc",
      environment: "test",
      tags: { component: "web", browser: expect.any(String) },
      exception: {
        values: [
          {
            type: "Error",
            value: "Error",
            stacktrace: {
              frames: [{ filename: "bundle.js", lineno: 1, colno: 25 }],
            },
          },
        ],
      },
    });
    for (const part of secret.split(" "))
      expect(JSON.stringify(result)).not.toContain(part);
    for (const key of [
      "request",
      "user",
      "extra",
      "contexts",
      "breadcrumbs",
      "sdkProcessingMetadata",
    ])
      expect(result).not.toHaveProperty(key);
    expect(hint.attachments).toBeUndefined();
    expect(beforeBreadcrumb()).toBeNull();
  });

  it("drops API errors and preserves a built-in exception class", () => {
    expect(
      filter({ type: undefined }, { originalException: new ApiError(403) }),
    ).toBeNull();
    const result = filter(
      {
        type: undefined,
        exception: { values: [{ type: "TypeError", value: secret }] },
      },
      {},
    );
    expect(result?.exception?.values?.[0]).toEqual({
      type: "TypeError",
      value: "TypeError",
    });
  });
});
