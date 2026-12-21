import { setTestFetch } from "../movement-form/test-request";
import type { ApiSchemas } from "@amuniva/api-client";
import { createMemoryHistory } from "@tanstack/react-router";
import { renderRoute } from "../../render-route.test-support";
import {
  act,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { beforeEach, expect, it } from "vitest";
import { makeRouter } from "../../router";

const spaceId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a0";
const personalId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a1";
const adminId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a2";
const memberId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a3";
const invitationId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a4";
const root = `/api/v1/spaces/${spaceId}`;
const household: ApiSchemas["Space"] = {
  id: spaceId,
  kind: "HOUSEHOLD",
  currencyCode: "USD",
  role: "ADMIN",
  name: "My home",
};
const members: ApiSchemas["HouseholdMember"][] = [
  {
    id: adminId,
    displayName: "Alex",
    role: "ADMIN",
    joinedAt: "2026-12-01T00:00:00Z",
    isSelf: true,
  },
  {
    id: memberId,
    displayName: "Sam",
    role: "MEMBER",
    joinedAt: "2026-12-02T00:00:00Z",
    isSelf: false,
  },
];
const future = new Date(Date.now() + 6 * 86_400_000).toISOString();

type Write = {
  method: string;
  path: string;
  key: string | null;
  body?: unknown;
};

function profile(overrides: Record<string, unknown> = {}) {
  return {
    email: "fixture@example.test",
    displayName: null,
    preferredLocale: "en",
    timeZone: "America/El_Salvador",
    remindersEnabled: true,
    emailVerified: true,
    avatarIcon: null,
    avatarColor: null,
    weekStart: "MONDAY",
    hideAmountsByDefault: false,
    ...overrides,
  };
}

beforeEach(() => {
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
});

it("shows slots and lets an admin invite, resend and revoke", async () => {
  let invitations: ApiSchemas["HouseholdInvitation"][] = [];
  const writes: Write[] = [];
  setTestFetch(async (input, init) => {
    const request =
      typeof input === "string" ? new Request(input, init) : (input as Request);
    const { pathname } = new URL(request.url);
    if (request.method === "GET") {
      switch (pathname) {
        case "/api/v1/me/profile":
          return Response.json(profile());
        case "/api/v1/spaces":
          return Response.json([
            {
              id: personalId,
              kind: "PERSONAL",
              role: "OWNER",
              currencyCode: "USD",
              name: "Personal",
            },
            household,
          ]);
        case root + "/plan":
          return Response.json({
            name: "FREE",
            version: 1,
            enforced: true,
            usage: [
              {
                resource: "members",
                used: members.length + invitations.length,
                limit: 3,
              },
            ],
          });
        case root + "/members":
          return Response.json(members);
        case root + "/invitations":
          return Response.json(invitations);
        case "/api/v1/household-invitations":
          return Response.json([]);
        case "/api/v1/me/shared-expense-inbox":
          return Response.json({ items: [], nextCursor: null });
        case root + "/shared-expenses/default-split":
          return Response.json({ splitMethod: "EQUAL", weights: [] });
      }
    }
    const key = request.headers.get("Idempotency-Key");
    switch (request.method + " " + pathname) {
      case "POST " + root + "/invitations": {
        const body = (await request.json()) as { email: string };
        writes.push({ method: "POST", path: pathname, key, body });
        const invitation: ApiSchemas["HouseholdInvitation"] = {
          id: invitationId,
          email: body.email,
          createdAt: new Date().toISOString(),
          expiresAt: future,
        };
        invitations = [invitation];
        return Response.json(invitation, { status: 201 });
      }
      case "POST " + root + "/invitations/" + invitationId + "/resend":
        writes.push({ method: "POST", path: pathname, key });
        return Response.json(
          {
            error: {
              code: "RATE_LIMITED",
              message: "Too many",
              requestId: "test",
              details: {},
            },
          },
          { status: 429, headers: { "Retry-After": "60" } },
        );
      case "DELETE " + root + "/invitations/" + invitationId:
        writes.push({ method: "DELETE", path: pathname, key });
        invitations = [];
        return new Response(null, { status: 204 });
    }
    throw new Error(`Unexpected request ${request.method} ${pathname}`);
  });
  const router = makeRouter(
    "en",
    createMemoryHistory({ initialEntries: ["/app/household"] }),
  );
  await renderRoute(router);

  await screen.findByRole(
    "heading",
    { level: 1, name: "Our household" },
    { timeout: 3000 },
  );
  expect(await screen.findByText("Plan · Free")).toBeVisible();
  expect(screen.getByText("Members and pending invitations")).toBeVisible();
  expect(screen.queryByText("2/6 spots used")).toBeNull();
  expect(screen.queryByText(/Limit reached/)).toBeNull();
  expect(screen.getByText(/2 \/ 3/)).toBeVisible();
  fireEvent.click(
    await screen.findByRole("button", { name: "Invite by email" }),
  );
  const invite = within(
    screen.getByRole("dialog", { name: "Invite by email" }),
  );
  fireEvent.click(invite.getByRole("button", { name: "Invite by email" }));
  expect(invite.getByRole("alert")).toHaveTextContent(
    "Enter a valid email address.",
  );
  fireEvent.change(invite.getByLabelText("Email address"), {
    target: { value: "  friend@example.test  " },
  });
  fireEvent.click(invite.getByRole("button", { name: "Invite by email" }));
  expect(await screen.findByText("friend@example.test")).toBeVisible();
  expect(await screen.findByText(/Limit reached/)).toBeVisible();
  expect(screen.getByText(/3 \/ 3/)).toBeVisible();
  expect(screen.getByText(/Expires in \d+ days/)).toBeVisible();
  expect(writes[0]).toMatchObject({
    method: "POST",
    path: root + "/invitations",
    key: expect.stringMatching(/^[0-9a-f-]{36}$/i),
    body: { email: "friend@example.test" },
  });

  fireEvent.click(
    screen.getByRole("button", { name: "Resend · friend@example.test" }),
  );
  expect(
    (await screen.findAllByText(/Try again in \d+ s\./)).length,
  ).toBeGreaterThan(0);
  await waitFor(() =>
    expect(
      screen.getByRole("button", { name: "Resend · friend@example.test" }),
    ).toBeDisabled(),
  );
  expect(writes[1]).toMatchObject({
    method: "POST",
    path: root + "/invitations/" + invitationId + "/resend",
  });

  fireEvent.click(
    screen.getByRole("button", { name: "Revoke · friend@example.test" }),
  );
  const revoke = within(
    screen.getByRole("dialog", { name: "Revoke invitation" }),
  );
  expect(revoke.getByText(/friend@example\.test/)).toBeVisible();
  fireEvent.click(revoke.getByRole("button", { name: "Revoke" }));
  await waitFor(() =>
    expect(screen.queryByText("friend@example.test")).toBeNull(),
  );
  expect(await screen.findByText(/2 \/ 3/)).toBeVisible();
  expect(screen.queryByText(/Limit reached/)).toBeNull();
  expect(writes[2]).toMatchObject({
    method: "DELETE",
    path: root + "/invitations/" + invitationId,
  });
});

it("shows pending invitations to an invitee without a household and accepts one", async () => {
  let myInvitations: ApiSchemas["PendingHouseholdInvitation"][] = [
    {
      id: invitationId,
      householdName: "Shared Home",
      inviterName: "Alex",
      expiresAt: future,
    },
  ];
  const writes: Write[] = [];
  setTestFetch(async (input, init) => {
    const request =
      typeof input === "string" ? new Request(input, init) : (input as Request);
    const { pathname } = new URL(request.url);
    if (request.method === "GET") {
      switch (pathname) {
        case "/api/v1/me/profile":
          return Response.json(profile());
        case "/api/v1/spaces":
          return Response.json([
            {
              id: personalId,
              kind: "PERSONAL",
              role: "OWNER",
              currencyCode: "USD",
              name: "Personal",
            },
          ]);
        case "/api/v1/household-invitations":
          return Response.json(myInvitations);
        case "/api/v1/me/shared-expense-inbox":
          return Response.json({ items: [], nextCursor: null });
        case root + "/shared-expenses/default-split":
          return Response.json({ splitMethod: "EQUAL", weights: [] });
      }
    }
    if (
      request.method === "POST" &&
      pathname === `/api/v1/household-invitations/${invitationId}/accept`
    ) {
      writes.push({ method: "POST", path: pathname, key: null });
      myInvitations = [];
      return new Response(null, { status: 204 });
    }
    throw new Error(`Unexpected request ${request.method} ${pathname}`);
  });
  const router = makeRouter(
    "en",
    createMemoryHistory({ initialEntries: ["/app/household"] }),
  );
  await renderRoute(router);
  expect(
    await screen.findByText(
      "You have pending invitations to join a household.",
    ),
  ).toBeVisible();
  expect(screen.getByText("Shared Home")).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Accept invitation" }));
  expect(await screen.findByText("You joined the household.")).toBeVisible();
  expect(writes).toEqual([
    {
      method: "POST",
      path: `/api/v1/household-invitations/${invitationId}/accept`,
      key: null,
    },
  ]);
});

it("redirects an anonymous invitation link to login and returns with the token", async () => {
  const token = "b".repeat(43);
  let profileCalls = 0;
  const writes: Write[] = [];
  setTestFetch(async (input, init) => {
    const request =
      typeof input === "string" ? new Request(input, init) : (input as Request);
    const { pathname } = new URL(request.url);
    if (request.method === "GET" && pathname === "/api/v1/me/profile") {
      profileCalls++;
      if (profileCalls === 1) {
        return Response.json(
          {
            error: {
              code: "UNAUTHENTICATED",
              message: "Session required",
              requestId: "test",
              details: {},
            },
          },
          { status: 401 },
        );
      }
      return Response.json(profile());
    }
    if (request.method === "POST" && pathname === "/api/v1/auth/login") {
      writes.push({ method: "POST", path: pathname, key: null });
      return new Response(null, { status: 204 });
    }
    if (
      request.method === "POST" &&
      pathname === "/api/v1/household-invitations/preview"
    ) {
      const body = (await request.json()) as { token: string };
      writes.push({ method: "POST", path: pathname, key: null, body });
      return Response.json({
        householdName: "Shared Home",
        inviterName: "Alex",
        expiresAt: future,
      });
    }
    throw new Error(`Unexpected request ${request.method} ${pathname}`);
  });
  const router = makeRouter(
    "en",
    createMemoryHistory({ initialEntries: ["/household-invitations"] }),
    { path: "/household-invitations", token },
  );
  await renderRoute(router);
  expect(await screen.findByRole("heading", { name: "Sign in" })).toBeVisible();
  expect(
    screen.getByText(
      "Use the email address that received the household invitation.",
    ),
  ).toBeVisible();
  expect(screen.queryByText(token, { exact: false })).toBeNull();
  expect(router.state.location.pathname).toBe("/login");
  expect(router.state.location.search).toEqual({
    redirect: "/household-invitations",
  });
  expect(sessionStorage.getItem("amuniva.household-invitation-token")).toBe(
    token,
  );
  fireEvent.change(screen.getByLabelText("Email address"), {
    target: { value: "fixture@example.test" },
  });
  fireEvent.change(screen.getByLabelText("Password"), {
    target: { value: "fixture-password" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Sign in" }));
  expect(await screen.findByText("Shared Home")).toBeVisible();
  expect(
    sessionStorage.getItem("amuniva.household-invitation-token"),
  ).toBeNull();
  expect(writes).toEqual([
    { method: "POST", path: "/api/v1/auth/login", key: null },
    {
      method: "POST",
      path: "/api/v1/household-invitations/preview",
      key: null,
      body: { token },
    },
  ]);
});

it("previews and accepts an invitation from the email link", async () => {
  const token = "a".repeat(43);
  const writes: Write[] = [];
  setTestFetch(async (input, init) => {
    const request =
      typeof input === "string" ? new Request(input, init) : (input as Request);
    const { pathname } = new URL(request.url);
    if (request.method === "GET" && pathname === "/api/v1/me/profile") {
      return Response.json(profile());
    }
    if (
      request.method === "POST" &&
      pathname === "/api/v1/household-invitations/preview"
    ) {
      const body = (await request.json()) as { token: string };
      writes.push({ method: "POST", path: pathname, key: null, body });
      return Response.json({
        householdName: "Shared Home",
        inviterName: null,
        expiresAt: future,
      });
    }
    if (
      request.method === "POST" &&
      pathname === "/api/v1/household-invitations/accept"
    ) {
      const body = (await request.json()) as { token: string };
      writes.push({ method: "POST", path: pathname, key: null, body });
      return new Response(null, { status: 204 });
    }
    throw new Error(`Unexpected request ${request.method} ${pathname}`);
  });
  const router = makeRouter(
    "en",
    createMemoryHistory({ initialEntries: ["/household-invitations"] }),
    { path: "/household-invitations", token },
  );
  await renderRoute(router);
  expect(await screen.findByText("Shared Home")).toBeVisible();
  expect(screen.getByText(/Household admin invited you/)).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Accept invitation" }));
  expect(await screen.findByText("You joined the household.")).toBeVisible();
  await act(async () => {
    await router.options.context.queryClient.invalidateQueries({
      queryKey: ["household-invitation-preview"],
    });
  });
  expect(screen.getByText("You joined the household.")).toBeVisible();
  expect(writes).toEqual([
    {
      method: "POST",
      path: "/api/v1/household-invitations/preview",
      key: null,
      body: { token },
    },
    {
      method: "POST",
      path: "/api/v1/household-invitations/accept",
      key: null,
      body: { token },
    },
  ]);
});

it.each([true, false])(
  "keeps unavailable invitation details private (verified %s)",
  async (emailVerified) => {
    const token = "c".repeat(43);
    let previews = 0;
    setTestFetch(async (input, init) => {
      const request =
        typeof input === "string"
          ? new Request(input, init)
          : (input as Request);
      const { pathname } = new URL(request.url);
      if (request.method === "GET" && pathname === "/api/v1/me/profile")
        return Response.json(profile({ emailVerified }));
      if (
        request.method === "POST" &&
        pathname === "/api/v1/household-invitations/preview"
      ) {
        previews++;
        return Response.json(
          {
            error: {
              code: "NOT_FOUND",
              message: "PRIVATE RAW ERROR",
              requestId: "test",
              details: {},
            },
          },
          { status: 404 },
        );
      }
      throw new Error("Unexpected invitation request");
    });
    const path = "/household-invitations";
    const router = makeRouter(
      "en",
      createMemoryHistory({ initialEntries: [path] }),
      { path, token },
    );
    await renderRoute(router);
    if (emailVerified) {
      expect(
        await screen.findByText(/expired or already been used/),
      ).toBeVisible();
      expect(screen.getByText(/ask the person who invited you/)).toBeVisible();
      expect(previews).toBe(1);
    } else {
      expect(
        await screen.findByText(
          "Verify your email address to respond to the invitation.",
        ),
      ).toBeVisible();
      expect(screen.getByRole("link", { name: "Profile" })).toHaveAttribute(
        "href",
        "/app/settings/profile",
      );
      expect(previews).toBe(0);
    }
    expect(
      screen.queryByRole("button", { name: "Accept invitation" }),
    ).toBeNull();
    expect(screen.queryByText(/PRIVATE RAW ERROR/)).toBeNull();
    expect(screen.queryByText(token, { exact: false })).toBeNull();
    expect(screen.getByRole("link", { name: "Back to home" })).toHaveAttribute(
      "href",
      "/app",
    );
  },
);
