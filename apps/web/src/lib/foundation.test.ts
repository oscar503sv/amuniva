import { describe, expect, it, vi } from "vitest";
import {
  colors,
  elevation,
  motion,
  radius,
  space,
  typography,
} from "@amuniva/design-tokens";
import tokenCss from "@amuniva/design-tokens/styles.css?raw";
import { ApiError, postAuth } from "./api";
import { formatDate, formatMoney, formatPercentage } from "./format";
import { takeLinkToken } from "./link-token";

describe("design tokens", () => {
  it("exports the Soft Organic palette and the shared scales", () => {
    expect(colors).toMatchObject({
      green: "#275E4C",
      sage: "#A7CCB1",
      ivory: "#F6F3EA",
      peach: "#E8B6A0",
      ink: "#233B32",
    });
    for (const [name, color] of Object.entries(colors)) {
      expect(tokenCss.toLowerCase()).toContain(
        `--color-${name}: ${color.toLowerCase()}`,
      );
    }
    expect(typography.family).toContain("Plus Jakarta Sans Variable");
    expect(space.lg).toBe("1rem");
    expect(radius.control).toBe("0.75rem");
    expect(elevation.raised).toContain("36px");
  });

  it("zeroes every motion duration and the entry distance under reduced motion", () => {
    const reduced = tokenCss.split(
      "@media (prefers-reduced-motion: reduce)",
    )[1];
    expect(reduced).toBeDefined();
    for (const duration of ["fast", "normal", "slow"] as const) {
      expect(tokenCss).toContain(`--motion-${duration}: ${motion[duration]}`);
      expect(reduced).toContain(
        `--motion-${duration}: ${motion.reducedDuration}`,
      );
    }
    expect(reduced).toContain(`--motion-distance: ${motion.reducedDistance}`);
  });
});

describe("API errors", () => {
  it("preserves the envelope and uses same-origin JSON requests", async () => {
    const envelope = {
      code: "VALIDATION_FAILED",
      message: "Solicitud inválida.",
      requestId: "test-id",
      details: { fields: ["email"] },
    };
    const fetch = vi
      .fn()
      .mockResolvedValue(Response.json({ error: envelope }, { status: 400 }));
    vi.stubGlobal("fetch", fetch);
    await expect(
      postAuth("register", {
        email: "user@example.test",
        password: "test password",
      }),
    ).rejects.toMatchObject({ status: 400, envelope });
    expect(fetch).toHaveBeenCalledWith("/api/v1/auth/register", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: '{"email":"user@example.test","password":"test password"}',
      credentials: "same-origin",
      redirect: "error",
      cache: "no-store",
    });
  });

  it("preserves an HTTP status when a gateway sends a non-JSON error", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(new Response("Bad Gateway", { status: 502 })),
    );
    const failure = postAuth("logout");
    await expect(failure).rejects.toBeInstanceOf(ApiError);
    await expect(failure).rejects.toMatchObject({
      status: 502,
      envelope: undefined,
    });
  });
});

describe("email link tokens", () => {
  it.each([
    "/confirm-email-change",
    "/register",
    "/verify-email",
    "/reset-password",
    "/household-invitations",
  ])("reads the fragment and replaces the URL for %s", (path) => {
    window.history.replaceState(
      { retained: true },
      "",
      path + "?other=1&token=query#token=one%2Btwo",
    );
    const initialLength = window.history.length;
    expect(takeLinkToken(window.location, window.history)).toBe("one+two");
    expect(window.location.hash).toBe("");
    expect(window.location.search).toBe("?other=1");
    expect(window.history.state).toEqual({ retained: true });
    expect(window.history.length).toBe(initialLength);
  });

  it("ignores tokens from the query and removes ambiguous fragments", () => {
    window.history.replaceState(
      null,
      "",
      "/reset-password?token=query#token=first&token=second",
    );
    expect(takeLinkToken(window.location, window.history)).toBeUndefined();
    expect(window.location.hash).toBe("");
    expect(window.location.search).toBe("");
    expect(takeLinkToken(window.location, window.history)).toBeUndefined();
    window.history.replaceState(null, "", "/");
  });

  it("removes both token sources on other routes without consuming them", () => {
    window.history.replaceState(
      null,
      "",
      "/login?token=query&next=app#token=fragment",
    );
    expect(takeLinkToken(window.location, window.history)).toBeUndefined();
    expect(
      window.location.pathname + window.location.search + window.location.hash,
    ).toBe("/login?next=app");

    window.history.replaceState(null, "", "/login?token=query#main-content");
    expect(takeLinkToken(window.location, window.history)).toBeUndefined();
    expect(window.location.search).toBe("");
    expect(window.location.hash).toBe("#main-content");
    window.history.replaceState(null, "", "/");
  });
});

describe("regional formatting", () => {
  it("preserves cents for large and negative amounts", () => {
    expect(formatMoney("9223372036854775807", "en")).toBe(
      "$92,233,720,368,547,758.07",
    );
    expect(formatMoney("-1", "en")).toBe("-$0.01");
    expect(formatMoney("150", "en", "JPY")).toBe("¥150");
  });

  it("formats dates in the profile time zone", () => {
    const instant = new Date("2026-12-17T01:00:00Z");
    expect(formatDate(instant, "en", "America/El_Salvador")).toBe(
      "Dec 16, 2026",
    );
  });
});

it("masks money with a constant-length placeholder and preserves its sign", () => {
  const hidden = { hidden: true };
  expect(formatMoney("1", "en", "USD", hidden)).toBe("$••••");
  expect(formatMoney("9223372036854775807", "en", "USD", hidden)).toBe("$••••");
  expect(formatMoney("-1", "en", "USD", hidden)).toBe("-$••••");
  expect(formatMoney("150", "en", "JPY", { ...hidden, showPlus: true })).toBe(
    "+¥••••",
  );
});

it("reuses money and fraction formatters by locale, currency and sign, never by amount", () => {
  const constructors = vi.spyOn(Intl, "NumberFormat");
  try {
    formatMoney("123", "en", "CAD");
    expect(constructors).toHaveBeenCalledTimes(2);
    formatMoney("-99", "en", "CAD", { hidden: true });
    expect(formatMoney("-1", "en", "CAD")).toMatch(/-CA\$0\.01/);
    expect(constructors).toHaveBeenCalledTimes(2);
    formatMoney("2", "es", "CAD");
    formatMoney("3", "en", "CAD", { showPlus: true });
    formatMoney("4", "en", "AUD");
    expect(constructors).toHaveBeenCalledTimes(8);
  } finally {
    constructors.mockRestore();
  }
});

it("reuses percentage formatters by locale across values", () => {
  const constructors = vi.spyOn(Intl, "NumberFormat");
  try {
    expect(formatPercentage(12.345, "en")).toBe("12.35%");
    expect(formatPercentage(50, "en")).toBe("50%");
    expect(constructors).toHaveBeenCalledOnce();
    formatPercentage(50, "es");
    expect(constructors).toHaveBeenCalledTimes(2);
  } finally {
    constructors.mockRestore();
  }
});

it("reuses date formatters by locale and time zone across instants", () => {
  const constructors = vi.spyOn(Intl, "DateTimeFormat");
  try {
    const first = new Date("2026-12-17T01:00:00Z");
    const second = new Date("2026-12-18T01:00:00Z");
    expect(formatDate(first, "en", "UTC")).toBe("Dec 17, 2026");
    expect(formatDate(second, "en", "UTC")).toBe("Dec 18, 2026");
    expect(constructors).toHaveBeenCalledOnce();
    formatDate(first, "es", "UTC");
    expect(formatDate(first, "en", "America/New_York")).toBe("Dec 16, 2026");
    expect(constructors).toHaveBeenCalledTimes(3);
  } finally {
    constructors.mockRestore();
  }
});
