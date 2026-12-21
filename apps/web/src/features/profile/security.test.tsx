import { setTestFetch } from "../movement-form/test-request";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryHistory } from "@tanstack/react-router";
import { fireEvent, render, screen, within } from "@testing-library/react";
import { expect, it } from "vitest";
import { I18n } from "../../lib/i18n";
import { renderRoute } from "../../render-route.test-support";
import { makeRouter } from "../../router";
import { SecuritySection } from "./security-section";

function showSecurity() {
  const client = new QueryClient();
  return render(
    <QueryClientProvider client={client}>
      <I18n initial="en">
        <SecuritySection email="owner@example.test" timeZone="UTC" />
      </I18n>
    </QueryClientProvider>,
  );
}
function button(name: string) {
  return screen.getByRole("button", { name });
}
function failure(code: string, status: number) {
  return Response.json(
    {
      error: {
        code,
        requestId: "test",
        message: "private failure",
        details: {},
      },
    },
    { status, headers: { "Retry-After": "60" } },
  );
}

it("validates registration policy and reuses a password attempt only in memory after a lost response", async () => {
  const keys: string[] = [];
  setTestFetch(async (input) => {
    const req = input as Request;
    if (req.method === "GET") return Response.json({ userId: "owner" });
    keys.push(req.headers.get("Idempotency-Key") ?? "");
    if (keys.length === 1) throw new TypeError("offline");
    return new Response(null, { status: 204 });
  });
  showSecurity();
  fireEvent.click(button("Change password"));
  const current = screen.getByLabelText("Current password");
  const next = screen.getByLabelText("New password");
  expect(current).toHaveAttribute("autocomplete", "current-password");
  expect(next).toHaveAttribute("autocomplete", "new-password");
  const form = next.closest("form")!;
  fireEvent.change(current, { target: { value: "old-long-passphrase" } });
  fireEvent.change(next, { target: { value: "short" } });
  fireEvent.submit(form);
  expect(next).toHaveFocus();
  expect(next).toHaveAttribute("aria-invalid", "true");
  expect(keys).toHaveLength(0);
  fireEvent.change(next, { target: { value: "new-long-passphrase" } });
  fireEvent.submit(form);
  fireEvent.submit(form);
  fireEvent.click(await screen.findByRole("button", { name: "Try again" }));
  expect(await screen.findByText(/Password updated/)).toBeVisible();
  expect(keys[0]).toBeTruthy();
  expect(keys).toEqual([keys[0], keys[0]]);
  expect(sessionStorage.length).toBe(0);
  expect(current).toHaveValue("");
  expect(next).toHaveValue("");
});

it("keeps reauthentication errors generic and respects the retry delay", async () => {
  let attempts = 0;
  setTestFetch(async (input) => {
    const req = input as Request;
    if (req.method === "GET") return Response.json({ userId: "owner" });
    return ++attempts === 1
      ? failure("INVALID_CREDENTIALS", 400)
      : failure("RATE_LIMITED", 429);
  });
  showSecurity();
  fireEvent.click(button("Change email"));
  const email = screen.getByLabelText("New email address");
  expect(email).toHaveAttribute("autocomplete", "email");
  fireEvent.change(email, { target: { value: "new@example.test" } });
  fireEvent.change(screen.getByLabelText("Current password"), {
    target: { value: "wrong-password" },
  });
  fireEvent.click(button("Send link"));
  expect(await screen.findByText(/verify your credentials/)).toBeVisible();
  expect(screen.queryByText("private failure")).not.toBeInTheDocument();
  fireEvent.click(button("Send link"));
  await screen.findByRole("group", { name: /60/ });
  expect(button("Send link")).toBeDisabled();
});

it("only offers revocation for other sessions and reloads the list", async () => {
  const current = {
    id: "current",
    browser: "Safari",
    createdAt: "2026-12-19T00:00:00Z",
    lastSeenAt: "2026-12-21T00:00:00Z",
    current: true,
  };
  const other = { ...current, id: "other", browser: "Firefox", current: false };
  const writes: string[] = [];
  setTestFetch(async (input) => {
    const req = input as Request;
    if (req.method === "GET")
      return Response.json(writes.length ? [current] : [current, other]);
    writes.push(req.method + " " + new URL(req.url).pathname);
    return new Response(null, { status: 204 });
  });
  showSecurity();
  fireEvent.click(button("Active sessions"));
  const row = (await screen.findByText("This session")).closest("li")!;
  expect(within(row).queryByRole("button")).toBeNull();
  fireEvent.click(button("Sign out of other sessions"));
  expect(
    await screen.findByText(/All other sessions have been signed out/),
  ).toBeVisible();
  expect(screen.queryByText("Firefox")).toBeNull();
  expect(writes).toEqual(["POST /api/v1/me/sessions/revoke-others"]);
});

it("confirms only on an explicit click and drops an invalid link", async () => {
  const path = "/confirm-email-change";
  let posts = 0;
  setTestFetch(async (input, init) => {
    const req =
      typeof input === "string" ? new Request(input, init) : (input as Request);
    if (req.method === "GET") return Response.json({ userId: "owner" });
    posts++;
    return failure("INVALID_TOKEN", 400);
  });
  const router = makeRouter(
    "en",
    createMemoryHistory({ initialEntries: [path] }),
    { path, token: "invalid-fixture" },
  );
  await renderRoute(router);
  const confirm = await screen.findByRole("button", {
    name: "Confirm email change",
  });
  expect(posts).toBe(0);
  fireEvent.click(confirm);
  await screen.findByText(/invalid|expired/i);
  expect(posts).toBe(1);
  expect(router.options.context?.getToken()).toBeUndefined();
  expect(
    screen.queryByRole("button", { name: "Confirm email change" }),
  ).toBeNull();
});

it("keeps setup secrets and one-time codes out of persistent browser storage", async () => {
  const secret = "A".repeat(32);
  const codes = Array.from({ length: 10 }, (_, index) =>
    String.fromCharCode(65 + index).repeat(26),
  );
  const posted: string[] = [];
  setTestFetch(async (input) => {
    const req = input as Request;
    if (req.url.endsWith("/auth/session"))
      return Response.json({ userId: "owner" });
    if (req.method === "GET")
      return Response.json({
        enabled: posted.length === 2,
        remaining: posted.length === 2 ? 10 : 0,
      });
    expect(req.headers.get("Idempotency-Key")).toBeTruthy();
    posted.push(await req.text());
    return Response.json(req.url.endsWith("/setup") ? { secret } : { codes });
  });
  showSecurity();
  fireEvent.click(button("Two-step verification"));
  fireEvent.change(await screen.findByLabelText("Current password"), {
    target: { value: "password-fixture" },
  });
  fireEvent.click(button("Set up authenticator"));
  await screen.findByText(secret);
  const input = await screen.findByLabelText("Verification code");
  fireEvent.change(input, { target: { value: "012345" } });
  fireEvent.click(button("Enable verification"));
  expect(await screen.findByText(codes[0]!)).toBeVisible();
  expect(screen.queryByText(secret)).toBeNull();
  expect(posted.map((value) => JSON.parse(value))).toEqual([
    { currentPassword: "password-fixture" },
    { code: "012345" },
  ]);
  fireEvent.click(button("I’ve saved my codes"));
  expect(await screen.findByText(/remaining: 10/)).toBeVisible();
  expect(screen.queryByText(codes[0]!)).toBeNull();
  expect(sessionStorage.length).toBe(0);
  expect(JSON.stringify(localStorage)).not.toContain(secret);
});

function mockExportDialog() {
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.open = true;
      },
    },
    close: {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.open = false;
      },
    },
  });
}

it.each(["", "   "])(
  "omits a blank export code (%j) with 2FA enabled",
  async (code) => {
    mockExportDialog();
    const bodies: unknown[] = [];
    setTestFetch(async (input) => {
      const req = input as Request;
      if (req.method === "GET")
        return Response.json({ enabled: true, remaining: 8 });
      bodies.push(await req.json());
      return failure("INVALID_CREDENTIALS", 400);
    });
    showSecurity();
    fireEvent.click(button("Export my data"));
    const current = await screen.findByLabelText("Current password");
    fireEvent.change(current, { target: { value: "current-pass" } });
    fireEvent.change(screen.getByLabelText("Authenticator or recovery code"), {
      target: { value: code },
    });
    fireEvent.submit(current.closest("form")!);
    expect(await screen.findByText(/verify your credentials/)).toBeVisible();
    expect(bodies).toEqual([{ currentPassword: "current-pass" }]);
  },
);

it("requires a second factor for export and keeps the full export cooldown across reopen", async () => {
  mockExportDialog();
  let attempts = 0;
  setTestFetch(async (input) => {
    const req = input as Request;
    if (req.method === "GET")
      return Response.json({ enabled: true, remaining: 8 });
    attempts++;
    expect(new URL(req.url).pathname).toBe("/api/v1/me/export");
    expect(await req.json()).toEqual({
      currentPassword: "current-pass",
      code: "123456",
    });
    return Response.json(
      {
        error: {
          code: "RATE_LIMITED",
          requestId: "test",
          message: "private failure",
          details: {},
        },
      },
      { status: 429, headers: { "Retry-After": "3600" } },
    );
  });
  showSecurity();
  fireEvent.click(button("Export my data"));
  const current = await screen.findByLabelText("Current password");
  fireEvent.change(current, { target: { value: "current-pass" } });
  fireEvent.change(screen.getByLabelText("Authenticator or recovery code"), {
    target: { value: "123456" },
  });
  const form = current.closest("form")!;
  fireEvent.submit(form);
  fireEvent.submit(form);
  expect(await screen.findByRole("group", { name: /3600/ })).toBeVisible();
  expect(button("Download ZIP")).toBeDisabled();
  fireEvent.click(button("Cancel"));
  fireEvent.click(button("Export my data"));
  expect(
    await screen.findByRole("button", { name: "Download ZIP" }),
  ).toBeDisabled();
  expect(screen.getByLabelText("Current password")).toHaveValue("");
  expect(attempts).toBe(1);
});
