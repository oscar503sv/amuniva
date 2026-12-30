import { setTestFetch } from "./test-request";
import "@testing-library/jest-dom/vitest";
import { afterEach, beforeAll, expect, it, vi } from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider, createMemoryHistory } from "@tanstack/react-router";
import { me, operations } from "./lib/queries";
import { invitations } from "./lib/queries/beta";
import { makeRouter } from "./app";
import { LanguageProvider } from "./lib/i18n";

beforeAll(() => {
  // jsdom has no native dialog top layer. Playwright exercises real focus and Escape.
  Object.assign(HTMLDialogElement.prototype, {
    showModal(this: HTMLDialogElement) {
      this.open = true;
    },
    close(this: HTMLDialogElement) {
      this.open = false;
    },
  });
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
async function show(path: string, handler: (req: Request) => Response) {
  vi.stubGlobal("scrollTo", vi.fn());
  setTestFetch(async (input) => handler(input as Request));
  const router = makeRouter();
  router.update({ history: createMemoryHistory({ initialEntries: [path] }) });
  await router.load();
  const client = new QueryClient();
  render(
    <QueryClientProvider client={client}>
      <LanguageProvider>
        <RouterProvider router={router} />
      </LanguageProvider>
    </QueryClientProvider>,
  );
  return client;
}
const anonymous = () =>
  Response.json(
    {
      error: {
        code: "UNAUTHENTICATED",
        message: "",
        requestId: "1",
        details: {},
      },
    },
    { status: 401 },
  );
it("requires the second step, shows codes once and clears the session on logout", async () => {
  let active = false;
  let logins = 0;
  await show("/", (req) => {
    expect(req.credentials).toBe("same-origin");
    switch (new URL(req.url).pathname) {
      case "/console/api/v1/me":
        return active
          ? Response.json({
              userId: "a",
              role: "Owner",
              permissions: ["self", "roles.manage", "audit.read"],
            })
          : anonymous();
      case "/console/api/v1/login":
        logins++;
        return Response.json({ secret: "test-enrollment" });
      case "/console/api/v1/verify":
        active = true;
        return Response.json({ codes: ["test-recovery"] });
      case "/console/api/v1/logout":
        active = false;
        return new Response(null, { status: 204 });
      default:
        throw Error("unexpected request");
    }
  });
  const email = await screen.findByLabelText("Email address");
  fireEvent.change(email, { target: { value: "user@example.test" } });
  fireEvent.change(screen.getByLabelText("Password"), {
    target: { value: "test-password" },
  });
  const form = email.closest("form")!;
  fireEvent.submit(form);
  fireEvent.submit(form);
  expect(await screen.findByText("test-enrollment")).toBeVisible();
  expect(logins).toBe(1);
  expect(screen.queryByText("Owner")).toBeNull();
  fireEvent.change(screen.getByLabelText("Authenticator code"), {
    target: { value: "123456" },
  });
  fireEvent.click(screen.getByText("Verify"));
  expect(await screen.findByText("test-recovery")).toBeVisible();
  fireEvent.click(screen.getByText("I’ve saved my codes"));
  expect(await screen.findByText("Owner")).toBeVisible();
  expect(screen.queryByText("test-recovery")).toBeNull();
  fireEvent.click(screen.getByText("Sign out"));
  expect(await screen.findByLabelText("Email address")).toBeVisible();
});
it.each(["Support", "Viewer", "Billing", "Admin"])(
  "does not fetch role data for %s",
  async (role) => {
    const paths: string[] = [];
    await show("/roles", (req) => {
      paths.push(new URL(req.url).pathname);
      return Response.json({
        userId: "a",
        role,
        permissions: role === "Admin" ? ["self", "audit.read"] : ["self"],
      });
    });
    expect(await screen.findByRole("alert")).toHaveTextContent("permission");
    expect(paths).toEqual(["/console/api/v1/me"]);
    fireEvent.click(screen.getByText("Español"));
    expect(screen.getByRole("alert")).toHaveTextContent("permiso");
  },
);
it("obeys Retry-After", async () => {
  await show("/", (req) =>
    req.method === "GET"
      ? anonymous()
      : Response.json({}, { status: 429, headers: { "Retry-After": "60" } }),
  );
  const email = await screen.findByLabelText("Email address");
  fireEvent.submit(email.closest("form")!);
  expect(await screen.findByText(/Try again in/)).toBeVisible();
  expect(screen.getByRole("button", { name: "Continue" })).toBeDisabled();
});

const account = {
  plan: { name: "FREE", version: 1, enforced: false },
  userId: "target",
  email: "target@example.test",
  status: "ACTIVE",
  sessions: 1,
  createdAt: "2026-01-02T00:00:00Z",
  verified: false,
  totp: false,
  households: [{ householdId: "home", name: "Casa" }],
};
async function showDirectory(
  permissions: string[],
  requests: Request[],
  result: typeof account & { consoleOwner?: boolean } = account,
  ownRole?: "Admin" | "Owner",
) {
  return show("/users", (req) => {
    const path = new URL(req.url).pathname;
    if (path.endsWith("/me"))
      return Response.json({
        userId: ownRole ? account.userId : "actor",
        role: ownRole,
        permissions: ["self", ...permissions],
      });
    requests.push(req);
    if (path.endsWith("/users/search")) return Response.json(result);
    if (path.endsWith("/households/search"))
      return Response.json({
        householdId: "home",
        name: "Casa",
        plan: result.plan,
        createdAt: account.createdAt,
        members: [
          {
            userId: ownRole && account.userId,
            role: "MEMBER",
            status: ownRole ? "ACTIVE" : "LEFT",
            joinedAt: account.createdAt,
          },
        ],
      });
    if (path.endsWith("/resend-verification"))
      return Response.json(
        {},
        { status: 429, headers: { "Retry-After": "1800" } },
      );
    if (path.endsWith("/grant-plus") || path.endsWith("/revoke-plus"))
      return new Response(null, { status: 204 });
    if (path.endsWith("/suspend")) return new Response(null, { status: 204 });
    throw Error("unexpected command");
  });
}
async function searchUser() {
  const input = await screen.findByLabelText("Exact email or user UUID");
  fireEvent.change(input, { target: { value: account.email } });
  fireEvent.submit(input.closest("form")!);
  fireEvent.submit(input.closest("form")!);
  expect(
    await screen.findByRole("heading", { name: account.email }),
  ).toBeVisible();
}
it("confirms a dated gift once and only sends the user ID", async () => {
  const requests: Request[] = [];
  await showDirectory(["directory.read", "plans.manage"], requests);
  await searchUser();
  fireEvent.click(await screen.findByRole("button", { name: "Grant Plus" }));
  expect(requests).toHaveLength(1);
  const reason = screen.getByLabelText("Reason");
  fireEvent.change(reason, { target: { value: "  Beta tester  " } });
  fireEvent.change(screen.getByLabelText(/Optional expiry/), {
    target: { value: "2030-06-15T10:30" },
  });
  fireEvent.submit(reason.closest("form")!);
  fireEvent.submit(reason.closest("form")!);
  await waitFor(() =>
    expect(
      requests.filter((r) => r.url.endsWith("/users/target/grant-plus")),
    ).toHaveLength(1),
  );
  expect(await requests[1]?.json()).toEqual({
    reason: "Beta tester",
    expiresAt: new Date("2030-06-15T10:30").toISOString(),
  });
});
it("denies a direct visit without directory permission", async () => {
  const requests: Request[] = [];
  await showDirectory([], requests);
  expect(await screen.findByRole("alert")).toHaveTextContent("permission");
  expect(screen.queryByRole("link", { name: "Users" })).toBeNull();
  expect(requests).toHaveLength(0);
});
it("keeps exact searches out of URLs, hides writes for Billing and anonymizes former members", async () => {
  const requests: Request[] = [];
  await showDirectory(["directory.read"], requests);
  await searchUser();
  expect(requests).toHaveLength(1);
  expect(requests[0]?.url).toMatch(/\/users\/search$/);
  expect(await requests[0]?.json()).toEqual({ query: account.email });
  expect(screen.queryByText("Close personal sessions")).toBeNull();
  expect(screen.queryByText("Suspend account")).toBeNull();
  expect(await screen.findByText("Plan · Free")).toBeVisible();
  expect(screen.queryByText("Grant Plus")).toBeNull();
  fireEvent.click(screen.getByText("Casa"));
  expect(await screen.findByText("Deleted account")).toBeVisible();
  expect(await requests[1]?.json()).toEqual({ query: "home" });
  fireEvent.click(screen.getByText("Español"));
  expect(screen.getByText("Cuenta eliminada")).toBeVisible();
  fireEvent.click(screen.getByText(/Volver a la ficha/));
  expect(screen.getByText(account.email)).toBeVisible();
});
it("offers support commands, confirms before sending and respects account cooldown", async () => {
  const requests: Request[] = [];
  await showDirectory(["directory.read", "users.support"], requests);
  await searchUser();
  expect(screen.getByText("Close personal sessions")).toBeVisible();
  expect(screen.queryByText("Suspend account")).toBeNull();
  fireEvent.click(screen.getByText("Resend verification"));
  expect(requests).toHaveLength(1);
  fireEvent.click(screen.getByText("Confirm action"));
  expect(await screen.findByText(/Try again in 1800 s/)).toBeVisible();
  expect(screen.getByRole("button", { name: "Confirm action" })).toBeDisabled();
  fireEvent.click(screen.getByText("Cancel"));
  expect(
    screen.getByRole("button", { name: "Resend verification" }),
  ).toBeDisabled();
  expect(
    screen.getByRole("button", { name: "Close personal sessions" }),
  ).toBeEnabled();
});
it("hides suspension of another console Owner while keeping support actions", async () => {
  await showDirectory(
    ["directory.read", "users.support", "users.moderate"],
    [],
    { ...account, verified: true, consoleOwner: true },
  );
  await searchUser();
  expect(screen.queryByRole("button", { name: "Suspend account" })).toBeNull();
  expect(
    screen.getByRole("button", { name: "Close personal sessions" }),
  ).toBeEnabled();
});

it("requires a reason, sends one command and reflects the suspended state", async () => {
  const requests: Request[] = [];
  await showDirectory(
    ["directory.read", "users.support", "users.moderate"],
    requests,
  );
  await searchUser();
  fireEvent.click(screen.getByText("Suspend account"));
  const reason = screen.getByLabelText("Reason");
  expect(reason).toBeRequired();
  fireEvent.change(reason, { target: { value: "Security review" } });
  fireEvent.submit(reason.closest("form")!);
  fireEvent.submit(reason.closest("form")!);
  expect(await screen.findByText("Suspended")).toBeVisible();
  expect(screen.getByText("Reactivate account")).toBeVisible();
  expect(requests).toHaveLength(2);
  expect(await requests[1]?.json()).toEqual({ reason: "Security review" });
});

it("clears the previous operator’s lookup when the session changes in another tab", async () => {
  const client = await showDirectory(["directory.read"], []);
  await searchUser();
  await act(async () => {
    client.setQueryData(me.queryKey, {
      userId: "other",
      role: "Billing",
      permissions: ["self", "directory.read"],
    });
  });
  expect(await screen.findByDisplayValue("")).toBeVisible();
  expect(screen.queryByText(account.email)).toBeNull();
});

it("shows the aggregate dashboard for Viewer and denies direct support navigation", async () => {
  const paths: string[] = [];
  const handler = (req: Request) => {
    const path = new URL(req.url).pathname;
    paths.push(path);
    if (path.endsWith("/me"))
      return Response.json({
        userId: "viewer",
        role: "Viewer",
        permissions: ["self", "operations.read"],
      });
    if (path.endsWith("/operations"))
      return Response.json({
        activeUsers: 42,
        activeHouseholds: 4,
        open: 2,
        pending: 0,
        resolved: 0,
        mailPending: 0,
        mailFailed: 0,
        oldestSeconds: 0,
        purgesFailed: 0,
        purgesPending: 0,
        exports: 0,
        weeks: [{ week: "2026-12-21", signups: 2, closures: 0 }],
      });
    throw Error("unexpected access");
  };
  await show("/", handler);
  expect(await screen.findByText("42")).toBeVisible();
  expect(screen.queryByRole("link", { name: "Support" })).toBeNull();
  fireEvent.click(screen.getByText("Español"));
  expect(screen.getByText("Altas y cierres definitivos")).toBeVisible();
  cleanup();
  await show("/support", handler);
  expect(await screen.findByRole("alert")).toHaveTextContent("permission");
  expect(paths.some((p) => p.includes("tickets"))).toBe(false);
});

it("lets Billing read and comment once, without assignment or state actions", async () => {
  const item = {
    id: "19abcdef-0000-7000-8000-000000000001",
    subject: "Case",
    createdAt: account.createdAt,
    status: "OPEN",
    priority: "HIGH",
  };
  let notes = 0;
  await show("/support", (req) => {
    const path = new URL(req.url).pathname;
    if (path.endsWith("/me"))
      return Response.json({
        userId: "staff",
        role: "Billing",
        permissions: ["self", "tickets.read"],
      });
    if (path.endsWith("/tickets")) return Response.json({ items: [item] });
    if (path.endsWith("/tickets/19abcdef-0000-7000-8000-000000000001"))
      return Response.json({ ...item, history: [] });
    if (path.endsWith("/note")) {
      notes++;
      return Response.json(
        {},
        { status: 429, headers: { "Retry-After": "60" } },
      );
    }
    throw Error("unexpected request");
  });
  fireEvent.click(await screen.findByRole("link", { name: "Case" }));
  const note = await screen.findByLabelText("Internal note");
  expect(screen.queryByText("Assign to me")).toBeNull();
  expect(screen.queryByText("New ticket")).toBeNull();
  expect(screen.queryByText("Change status")).toBeNull();
  fireEvent.change(note, { target: { value: "Internal" } });
  fireEvent.submit(note.closest("form")!);
  fireEvent.submit(note.closest("form")!);
  expect(await screen.findByText(/Try again in/)).toBeVisible();
  expect(notes).toBe(1);
  expect(screen.getByRole("button", { name: "Add note" })).toBeDisabled();
  fireEvent.click(screen.getByText("Español"));
  expect(screen.getByText("Añadir nota")).toBeVisible();
});

for (const role of ["Owner", "Admin"] as const) {
  for (const active of [false, true]) {
    it(`checks personal and household self-service for ${role} with active grant ${active}`, async () => {
      const plan = active
        ? { ...account.plan, name: "PLUS", grantId: "gift" }
        : account.plan;
      await showDirectory(
        ["directory.read", "plans.manage"],
        [],
        { ...account, plan },
        role,
      );
      await searchUser();
      const label = active ? "Revoke Plus" : "Grant Plus";
      const check = async () => {
        expect(
          await screen.findByText(active ? "Plan · Plus" : "Plan · Free"),
        ).toBeVisible();
        expect(Boolean(screen.queryByRole("button", { name: label }))).toBe(
          role === "Owner",
        );
      };
      await check();
      fireEvent.click(screen.getByText("Casa"));
      await screen.findByRole("heading", { name: "Casa" });
      await check();
    });
  }
}

it("limits beta invitations to staff with beta.manage and locks duplicate submissions", async () => {
  let sent = 0;
  const recipient = "guest@example.test";
  await show("/invitations", (req) => {
    const path = new URL(req.url).pathname;
    if (path.endsWith("/me"))
      return Response.json({
        role: "Admin",
        userId: "staff",
        permissions: ["self", "beta.manage"],
      });
    if (!path.endsWith("/beta-invitations")) throw Error("unexpected request");
    if (req.method === "POST") {
      sent++;
      return new Response(null, { status: 204 });
    }
    return Response.json({
      items: sent
        ? [
            {
              id: "invitation",
              email: recipient,
              locale: "en",
              status: "PENDING",
              expiresAt: "2026-12-31T00:00:00Z",
            },
          ]
        : [],
    });
  });
  const input = await screen.findByLabelText("Email address");
  fireEvent.change(input, { target: { value: recipient } });
  for (let n = 0; n < 2; n++) fireEvent.submit(input.closest("form")!);
  expect(await screen.findByText(recipient)).toBeVisible();
  expect(sent).toBe(1);
  expect(
    screen.getByRole("button", { name: "Cancel invitation " + recipient }),
  ).toBeVisible();
});

it("denies the invitation page to support without loading any addresses", async () => {
  const paths: string[] = [];
  await show("/invitations", (req) => {
    paths.push(new URL(req.url).pathname);
    return Response.json({
      role: "Support",
      userId: "staff",
      permissions: ["self", "directory.read"],
    });
  });
  await screen.findByRole("alert");
  expect(screen.queryByRole("link", { name: "Invitations" })).toBeNull();
  expect(paths).toEqual(["/console/api/v1/me"]);
});

it("keeps recipient waits separate from other sends and cancellations", async () => {
  const limited = "limited@example.test";
  const other = "other@example.test";
  let cancelled = false;
  await show("/invitations", (req) => {
    const path = new URL(req.url).pathname;
    if (path.endsWith("/me"))
      return Response.json({
        role: "Admin",
        userId: "staff",
        permissions: ["self", "beta.manage"],
      });
    if (req.method === "GET")
      return Response.json({
        items: [limited, other].map((email, id) => ({
          id: String(id),
          email,
          locale: "en",
          status: cancelled && id === 0 ? "CANCELLED" : "PENDING",
          expiresAt: "2026-12-31T00:00:00Z",
        })),
      });
    if (path.endsWith("/0/cancel")) {
      cancelled = true;
      return new Response(null, { status: 204 });
    }
    return Response.json({}, { status: 429, headers: { "Retry-After": "60" } });
  });
  const resend = (email: string) =>
    screen.getByRole("button", { name: "Resend " + email });
  const cancel = (email: string) =>
    screen.getByRole("button", { name: "Cancel invitation " + email });
  const send = await screen.findByRole("button", { name: "Send invitation" });
  await screen.findByText(limited);
  fireEvent.click(resend(limited));
  await screen.findByText(/Try again in/);
  expect(resend(limited)).toBeDisabled();
  expect(resend(other)).toBeEnabled();
  expect(cancel(limited)).toBeEnabled();
  expect(cancel(other)).toBeEnabled();
  expect(send).toBeEnabled();
  const input = screen.getByLabelText("Email address");
  fireEvent.change(input, { target: { value: "new@example.test" } });
  fireEvent.click(send);
  await waitFor(() =>
    expect(screen.getAllByText(/Try again in/)).toHaveLength(2),
  );
  expect(send).toBeDisabled();
  fireEvent.change(input, { target: { value: "next@example.test" } });
  expect(send).toBeEnabled();
  fireEvent.change(input, { target: { value: "NEW@example.test" } });
  expect(send).toBeDisabled();
  expect(resend(limited)).toBeDisabled();
  expect(cancel(limited)).toBeEnabled();
  fireEvent.click(cancel(limited));
  expect(cancelled).toBe(false);
  fireEvent.click(screen.getByRole("button", { name: "Keep invitation" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(cancelled).toBe(false);
  fireEvent.click(cancel(limited));
  fireEvent.click(screen.getByRole("button", { name: "Confirm cancellation" }));
  expect(await screen.findByText("Invitation cancelled.")).toBeVisible();
  expect(screen.getByText("Cancelled", { selector: ".badge" })).toBeVisible();
  expect(cancelled).toBe(true);
  await waitFor(() =>
    expect(screen.getByRole("heading", { name: "Last 30 days" })).toHaveFocus(),
  );
});

const counts = {
  activeUsers: 20,
  activeHouseholds: 3,
  open: 2,
  pending: 1,
  resolved: 4,
  mailPending: 1,
  mailFailed: 0,
  oldestSeconds: 899,
  purgesFailed: 0,
  purgesPending: 2,
  exports: 0,
  weeks: [],
  beta: { sent: 60, registered: 40, verified: 30, active: 15 },
  unassigned: 0,
  expiring: 0,
  expired: 0,
};
it.each([
  [
    "Owner",
    [
      "tickets.read",
      "tickets.manage",
      "directory.read",
      "beta.manage",
      "roles.manage",
      "audit.read",
    ],
    6,
  ],
  [
    "Admin",
    [
      "tickets.read",
      "tickets.manage",
      "directory.read",
      "beta.manage",
      "audit.read",
    ],
    5,
  ],
  ["Support", ["tickets.read", "tickets.manage", "directory.read"], 3],
  ["Billing", ["tickets.read", "directory.read"], 3],
  ["Viewer", [], 1],
] as const)(
  "limits navigation and actionable alerts for %s",
  async (role, permissions, total) => {
    await show("/", (req) =>
      Response.json(
        req.url.endsWith("/me")
          ? {
              userId: "actor",
              role,
              permissions: ["operations.read", ...permissions],
            }
          : {
              ...counts,
              oldestSeconds: 900,
              unassigned: 2,
              expired: 1,
              expiring: 3,
              mailFailed: 1,
              purgesFailed: 1,
            },
      ),
    );
    await screen.findByText("Beta progress");
    const nav = screen.getByRole("navigation");
    expect(nav.querySelectorAll("a")).toHaveLength(total);
    expect(nav.querySelector('[aria-current="page"]')).toHaveTextContent(
      "Home",
    );
    expect(document.title).toMatch(/Operations dashboard/);
    expect(document.querySelectorAll(".issues li")).toHaveLength(6);
    expect(
      document.querySelectorAll('.issues a[href*="support"]'),
    ).toHaveLength(role === "Viewer" ? 0 : 1);
    expect(
      document.querySelectorAll('.issues a[href*="invitations"]'),
    ).toHaveLength(role === "Owner" || role === "Admin" ? 2 : 0);
    expect(screen.queryByText("Subscribers")).toBeNull();
  },
);
it("shows all clear one second before the mail threshold", async () => {
  await show("/", (req) =>
    Response.json(
      req.url.endsWith("/me")
        ? { role: "Viewer", permissions: ["operations.read"] }
        : counts,
    ),
  );
  expect(await screen.findByText("All clear")).toBeVisible();
  expect(screen.getByText(/14 min/)).toBeVisible();
});

const ticketId = "019abcde-1234-7000-8000-0123456789ab";
const staffId = "019abcde-1234-7000-8000-0123456789ac";
const alias = "ab".repeat(16);
it("restores a staff filter and a case from clean direct URLs without searching for customers", async () => {
  const paths: string[] = [];
  const writes: Request[] = [];
  const handler = (req: Request) => {
    const url = new URL(req.url);
    paths.push(url.pathname + url.search);
    if (url.pathname.endsWith("/me"))
      return Response.json({
        userId: "operator",
        role: "Support",
        permissions: ["tickets.read", "tickets.manage", "directory.read"],
      });
    if (url.pathname.endsWith("/assignee")) {
      writes.push(req);
      return new Response(null, { status: 204 });
    }
    if (url.pathname.endsWith("/ticket-staff"))
      return Response.json([
        {
          userId: staffId,
          email: "team@example.test",
          role: "Billing",
          filter: alias,
        },
        {
          userId: "second",
          email: "second@example.test",
          role: "Admin",
          filter: "cd".repeat(16),
        },
      ]);
    const item = {
      id: ticketId,
      userId: account.userId,
      subject: "Case",
      status: "OPEN",
      priority: "HIGH",
      createdAt: account.createdAt,
      assignee: staffId,
      assigneeEmail: "team@example.test",
    };
    if (url.pathname.endsWith("/tickets"))
      return Response.json({ items: [item] });
    return Response.json({
      ...item,
      history: [
        {
          id: "h",
          actor: "previous",
          action: "TICKET_CREATE",
          at: item.createdAt,
        },
      ],
    });
  };
  const search = "?status=OPEN&assignee=" + alias;
  await show("/support" + search, handler);
  fireEvent.click(await screen.findByRole("link", { name: "Case" }));
  expect(
    await screen.findByText("Former staff", { exact: false }),
  ).toBeVisible();
  expect(
    paths.some((p) => p.includes("status=OPEN") && p.includes(staffId)),
  ).toBe(true);
  cleanup();
  await show("/support/" + ticketId + search, handler);
  await screen.findByRole("heading", { name: "Case" });
  await screen.findByRole("option", { name: "team@example.test · Billing" });
  const select = screen.getByLabelText("Assignee");
  expect(select).toHaveValue(staffId);
  fireEvent.change(select, { target: { value: "second" } });
  fireEvent.click(screen.getByRole("button", { name: "Assign" }));
  await screen.findByText("Action completed.");
  expect(writes).toHaveLength(1);
  expect(await writes[0]?.json()).toEqual({ assignee: "second" });
  expect(screen.getByRole("link", { name: "Support" })).toHaveAttribute(
    "aria-current",
    "page",
  );
  fireEvent.click(screen.getByRole("button", { name: "Back to tickets" }));
  await screen.findByRole("link", { name: "Case" });
  expect(screen.getByLabelText("Assignee")).toHaveValue(alias);
  expect(screen.getByLabelText("Status")).toHaveValue("OPEN");
  expect(paths.some((p) => p.includes("search"))).toBe(false);
});
it("rejects invalid case IDs and discards untrusted filter values", async () => {
  const calls: string[] = [];
  const handler = (req: Request) => {
    if (req.url.endsWith("/me"))
      return Response.json({ role: "Billing", permissions: ["tickets.read"] });
    calls.push(req.url);
    return Response.json({ items: [] });
  };
  await show("/support/bad", handler);
  await screen.findByRole("alert");
  expect(calls).toHaveLength(0);
  cleanup();
  await show(
    "/support?status=bad&assignee=" + staffId + "&cursor=bad",
    handler,
  );
  await screen.findByText(/No tickets match/);
  expect(calls).toHaveLength(1);
  expect(calls[0]).toMatch(/tickets$/);
});
it("only looks up accepted invitations on demand, with the exact ID in a POST", async () => {
  const post: Request[] = [];
  const handler = (req: Request) => {
    if (req.url.endsWith("/me"))
      return Response.json({
        role: "Admin",
        userId: "actor",
        permissions: ["beta.manage", "directory.read"],
      });
    if (req.method === "POST") {
      post.push(req);
      return Response.json(account);
    }
    expect(req.url).toMatch(/beta-invitations\?status=ACCEPTED$/);
    return Response.json({
      items: [
        {
          id: "i",
          userId: staffId,
          email: account.email,
          status: "ACCEPTED",
          locale: "en",
          expiresAt: account.createdAt,
        },
      ],
    });
  };
  for (let i = 0; i < 2; i++) {
    await show("/invitations?status=ACCEPTED", handler);
    await screen.findByRole("button", { name: "View account" });
    expect(document.body).toHaveFocus();
    expect(post).toHaveLength(0);
    if (i === 0) cleanup();
  }
  fireEvent.click(screen.getByRole("button", { name: "View account" }));
  await screen.findByRole("heading", { name: account.email });
  expect(post).toHaveLength(1);
  expect(post[0]?.url).toMatch(/users\/search$/);
  expect(await post[0]?.json()).toEqual({ query: staffId });
  expect(screen.getByRole("heading", { name: account.email })).toHaveFocus();
  fireEvent.click(screen.getByRole("button", { name: "Back to invitations" }));
  expect(
    await screen.findByRole("button", { name: "View account" }),
  ).toHaveFocus();
  expect(post).toHaveLength(1);
});

it("distinguishes the oldest wait from the number of pending emails", async () => {
  await show("/", (req) =>
    Response.json(
      req.url.endsWith("/me")
        ? { role: "Viewer", permissions: ["operations.read"] }
        : { ...counts, mailPending: 4, oldestSeconds: 1200 },
    ),
  );
  expect(await screen.findByText("20 min")).toBeVisible();
  expect(
    screen.getByText(/pending emails\. The oldest/).closest("li"),
  ).toHaveTextContent(
    "4 pending emails. The oldest has been waiting at least 15 min.",
  );
  fireEvent.click(screen.getByRole("button", { name: "Español" }));
  expect(
    screen.getByText(/correos pendientes\. El más antiguo/).closest("li"),
  ).toHaveTextContent(
    "4 correos pendientes. El más antiguo lleva al menos 15 min en cola.",
  );
  expect(screen.getByText("20 min")).toBeVisible();
});

it("explains an expired staff alias and waits for an explicit reset", async () => {
  const calls: string[] = [];
  await show("/support?assignee=" + alias, (req) => {
    if (req.url.endsWith("/me"))
      return Response.json({
        userId: "actor",
        role: "Admin",
        permissions: ["tickets.read", "tickets.manage"],
      });
    if (req.url.endsWith("/ticket-staff")) return Response.json([]);
    calls.push(req.url);
    return Response.json({ items: [] });
  });
  expect(
    await screen.findByText("This assignee filter is no longer available."),
  ).toBeVisible();
  expect(calls).toHaveLength(0);
  fireEvent.click(screen.getByRole("button", { name: "Clear filters" }));
  await screen.findByText(/No tickets match/);
  expect(calls).toHaveLength(1);
  expect(calls[0]).toMatch(/tickets$/);
});

it("clears an open record on same-section navigation without another search", async () => {
  let searches = 0;
  await show("/invitations?status=ACCEPTED", (req) => {
    if (req.url.endsWith("/me"))
      return Response.json({
        role: "Admin",
        permissions: ["beta.manage", "directory.read"],
      });
    if (req.method === "POST") {
      searches++;
      return Response.json(account);
    }
    return Response.json({
      items: [
        {
          id: "invitation",
          userId: staffId,
          email: account.email,
          status: "ACCEPTED",
          locale: "en",
          expiresAt: account.createdAt,
        },
      ],
    });
  });
  for (let i = 1; i <= 2; i++) {
    fireEvent.click(
      await screen.findByRole("button", { name: "View account" }),
    );
    await screen.findByRole("heading", { name: account.email });
    fireEvent.click(screen.getByRole("link", { name: "Invitations" }));
    await screen.findByRole("button", { name: "View account" });
    await waitFor(() =>
      expect(screen.getByLabelText("Status")).toHaveValue(""),
    );
    expect(searches).toBe(i);
  }
});

it("removes the expired invitation alert after confirmed cancellation and fresh counts", async () => {
  let cancelled = false;
  await show("/", (req) => {
    if (req.url.endsWith("/me"))
      return Response.json({
        role: "Admin",
        permissions: ["operations.read", "beta.manage"],
      });
    if (req.url.endsWith("/operations"))
      return Response.json({ ...counts, expired: cancelled ? 0 : 1 });
    if (
      req.url.endsWith("/beta-invitations/old/cancel") &&
      req.method === "POST"
    ) {
      cancelled = true;
      return new Response(null, { status: 204 });
    }
    expect(req.url).toMatch(/beta-invitations\?status=EXPIRED$/);
    return Response.json({
      items: cancelled
        ? []
        : [
            {
              id: "old",
              email: account.email,
              status: "EXPIRED",
              locale: "en",
              expiresAt: account.createdAt,
            },
          ],
    });
  });
  const alert = await screen.findByText(
    "Expired invitations without acceptance",
  );
  fireEvent.click(alert.querySelector("a")!);
  fireEvent.click(
    await screen.findByRole("button", {
      name: "Cancel invitation " + account.email,
    }),
  );
  expect(await screen.findByText(/This will cancel the expired/)).toBeVisible();
  expect(cancelled).toBe(false);
  fireEvent.click(screen.getByRole("button", { name: "Confirm cancellation" }));
  await screen.findByText("No invitations yet.");
  await waitFor(() =>
    expect(screen.getByRole("heading", { name: "Last 30 days" })).toHaveFocus(),
  );
  expect(cancelled).toBe(true);
  fireEvent.click(screen.getByRole("link", { name: "Home" }));
  await screen.findByText("All clear");
  expect(
    screen.queryByText("Expired invitations without acceptance"),
  ).toBeNull();
});

it.each([404, 429, 200])(
  "preserves the household across a member lookup returning %s",
  async (status) => {
    let searches = 0;
    await show("/users", (req) => {
      if (req.url.endsWith("/me"))
        return Response.json({
          role: "Billing",
          permissions: ["directory.read"],
        });
      searches++;
      if (req.url.endsWith("/households/search"))
        return Response.json({
          householdId: "home",
          name: "Casa",
          plan: account.plan,
          createdAt: account.createdAt,
          members: [
            {
              userId: account.userId,
              joinedAt: account.createdAt,
              role: "MEMBER",
              status: "ACTIVE",
            },
          ],
        });
      if (searches === 1 || status === 200) return Response.json(account);
      return Response.json({}, { status, headers: { "Retry-After": "60" } });
    });
    await searchUser();
    fireEvent.click(screen.getByRole("button", { name: "Casa" }));
    const member = () => screen.findByRole("button", { name: /View account/ });
    fireEvent.click(await member());
    if (status === 200) {
      expect(
        await screen.findByRole("heading", { name: account.email }),
      ).toHaveFocus();
      fireEvent.click(
        screen.getByRole("button", { name: "Back to household" }),
      );
      expect(await member()).toHaveFocus();
    } else {
      expect(await screen.findByRole("alert")).toHaveTextContent(
        status === 429 ? "Request limit reached" : "No match found",
      );
      if (status === 404) expect(await member()).toHaveFocus();
      if (status === 429) {
        expect(screen.getByRole("heading", { name: "Casa" })).toHaveFocus();
        expect(await member()).toBeDisabled();
        expect(screen.getByText(/Try again in/)).toBeVisible();
      }
    }
    expect(await screen.findByRole("heading", { name: "Casa" })).toBeVisible();
    expect(searches).toBe(3);
  },
);

it("falls back to the list heading when the originating invitation disappears", async () => {
  const client = await show("/invitations", (req) => {
    if (req.url.endsWith("/me"))
      return Response.json({
        role: "Admin",
        permissions: ["beta.manage", "directory.read"],
      });
    if (req.method === "POST") return Response.json(account);
    return Response.json({
      items: [
        {
          id: "old",
          userId: staffId,
          email: account.email,
          status: "ACCEPTED",
          locale: "en",
          expiresAt: account.createdAt,
        },
      ],
    });
  });
  fireEvent.click(await screen.findByRole("button", { name: "View account" }));
  await screen.findByRole("heading", { name: account.email });
  act(() => {
    client.setQueryData(invitations().queryKey, { items: [] });
  });
  fireEvent.click(screen.getByRole("button", { name: "Back to invitations" }));
  expect(
    await screen.findByRole("heading", { name: "Last 30 days" }),
  ).toHaveFocus();
});

it("groups the user record and links to payments only with permission", async () => {
  await showDirectory(["directory.read", "payments.read"], [], {
    ...account,
    households: [],
  });
  await searchUser();
  const plan = (await screen.findByText("Plan · Free")).closest("div")!;
  expect(within(plan).getByRole("link", { name: "Payments" })).toBeVisible();
  expect(screen.getByRole("heading", { name: "App access" })).toBeVisible();
  expect(screen.getByText("Not a member of any household.")).toBeVisible();
  expect(screen.queryByRole("heading", { name: "Account actions" })).toBeNull();
});

it("moves focus into inline forms and back to their origin", async () => {
  await showDirectory(["directory.read", "plans.manage", "users.moderate"], []);
  await searchUser();
  fireEvent.click(await screen.findByRole("button", { name: "Grant Plus" }));
  expect(
    screen.getByRole("heading", { name: "Grant Plus · " + account.email }),
  ).toHaveFocus();
  fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
  expect(screen.getByRole("button", { name: "Grant Plus" })).toHaveFocus();
  fireEvent.click(screen.getByRole("button", { name: "Suspend account" }));
  expect(
    screen.getByRole("heading", { name: "Suspend account · " + account.email }),
  ).toHaveFocus();
  fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
  expect(
    screen.getByRole("heading", { name: "Account actions" }),
  ).toHaveFocus();
});

it("sends a multiline note as the single line accepted by the API", async () => {
  const sent: Promise<unknown>[] = [];
  const item = {
    id: "19abcdef-0000-7000-8000-000000000001",
    subject: "Case",
    createdAt: account.createdAt,
    status: "OPEN",
    priority: "NORMAL",
    history: [],
  };
  await show("/support/" + item.id, (req) => {
    if (req.url.endsWith("/me"))
      return Response.json({
        userId: "staff",
        role: "Billing",
        permissions: ["self", "tickets.read"],
      });
    if (req.url.endsWith("/note")) {
      sent.push(req.json());
      return new Response(null, { status: 204 });
    }
    return Response.json(item);
  });
  const note = await screen.findByLabelText("Internal note");
  fireEvent.change(note, { target: { value: " First line\n\nSecond line " } });
  fireEvent.submit(note.closest("form")!);
  expect(await screen.findByText("Action completed.")).toBeVisible();
  expect(await Promise.all(sent)).toEqual([{ note: "First line Second line" }]);
});

it("clears direct user details when selecting Users again", async () => {
  const requests: Request[] = [];
  await showDirectory(["directory.read"], requests);
  await searchUser();
  fireEvent.click(screen.getByRole("link", { name: "Users" }));
  await waitFor(() =>
    expect(screen.queryByRole("heading", { name: account.email })).toBeNull(),
  );
  expect(requests).toHaveLength(1);
});

const plusPayment = {
  id: "19abcdef-0000-7000-8000-000000000005",
  userId: "19abcdef-0000-7000-8000-000000000006",
  term: "MONTH",
  live: false,
  status: "PAID",
  recorded: account.createdAt,
  start: account.createdAt,
  end: "2026-02-02T00:00:00Z",
};
it("requires both confirmations on late requests and blocks duplicate writes", async () => {
  const requests: Request[] = [];
  await show("/payments/" + plusPayment.id, (req) => {
    const path = new URL(req.url).pathname;
    if (path.endsWith("/me"))
      return Response.json({
        userId: "actor",
        role: "Billing",
        permissions: ["self", "payments.read", "payments.refund"],
      });
    if (path.endsWith("/refund")) {
      requests.push(req);
      return Response.json(
        {},
        { status: 429, headers: { "Retry-After": "60" } },
      );
    }
    return Response.json({
      ...plusPayment,
      amount: "6.99",
      preview: {
        account: "ACTIVE",
        gift: false,
        late: true,
        version: "v1",
        moved: 0,
      },
    });
  });
  fireEvent.click(await screen.findByRole("button", { name: "Hide amounts" }));
  expect(screen.queryByText("USD 6.99")).toBeNull();
  fireEvent.click(await screen.findByRole("button", { name: "Record refund" }));
  expect(screen.getByText(/No paid coverage/)).toBeVisible();
  const submit = screen.getByRole("button", { name: "Confirm record" });
  fireEvent.click(screen.getByLabelText(/already issued/));
  expect(submit).toBeDisabled();
  fireEvent.click(screen.getByLabelText(/confirm an exception/));
  expect(submit).toBeEnabled();
  fireEvent.change(screen.getByLabelText("Reason"), {
    target: { value: "ERROR" },
  });
  expect(submit).toBeDisabled();
  fireEvent.click(screen.getByLabelText(/already issued/));
  expect(submit).toBeEnabled();
  fireEvent.change(screen.getByLabelText("Reason"), {
    target: { value: "REQUEST" },
  });
  expect(submit).toBeDisabled();
  expect(screen.getByLabelText(/already issued/)).not.toBeChecked();
  expect(screen.getByLabelText(/confirm an exception/)).not.toBeChecked();
  fireEvent.click(screen.getByLabelText(/already issued/));
  fireEvent.click(screen.getByLabelText(/confirm an exception/));
  fireEvent.submit(submit.closest("form")!);
  fireEvent.submit(submit.closest("form")!);
  expect(await screen.findByText(/Try again in/)).toBeVisible();
  expect(requests).toHaveLength(1);
  expect(await requests[0]?.json()).toEqual({
    reason: "REQUEST",
    version: "v1",
    confirmation: "WOMPI_REFUNDED_LATE",
  });
  expect(submit).toBeDisabled();
  fireEvent.click(screen.getByText("Español"));
  expect(screen.getByText(/irreversible/)).toBeVisible();
});
it.each(["Admin", "Billing", "Support", "Viewer"])(
  "guards payment details and self refunds for %s",
  async (role) => {
    let reads = 0;
    await show("/payments/" + plusPayment.id, (req) => {
      if (new URL(req.url).pathname.endsWith("/me"))
        return Response.json({
          userId: role === "Support" ? "actor" : plusPayment.userId,
          role,
          permissions:
            role === "Viewer"
              ? ["self"]
              : role === "Support"
                ? ["payments.read"]
                : ["payments.read", "payments.refund"],
        });
      reads++;
      return Response.json({
        ...plusPayment,
        preview: { late: false, moved: 0, gift: false, version: "v1" },
      });
    });
    if (role === "Viewer") {
      expect(await screen.findByRole("alert")).toHaveTextContent("permission");
      expect(reads).toBe(0);
    } else expect(await screen.findByText(/1 month/)).toBeVisible();
    expect(screen.queryByRole("button", { name: "Record refund" })).toBeNull();
  },
);
it("loads only the requested buyer's payments and keeps searches out of the URL", async () => {
  const requests: Request[] = [];
  await show("/users", (req) => {
    const path = new URL(req.url).pathname;
    if (path.endsWith("/me"))
      return Response.json({
        userId: "actor",
        role: "Billing",
        permissions: [
          "self",
          "directory.read",
          "payments.read",
          "payments.refund",
        ],
      });
    if (path.endsWith("/users/search"))
      return Response.json({ ...account, userId: plusPayment.userId });
    requests.push(req);
    return Response.json({ items: [] });
  });
  await searchUser();
  fireEvent.click(screen.getAllByRole("link", { name: "Payments" }).at(-1)!);
  expect(await screen.findByText(/No payments match/)).toBeVisible();
  expect(await requests[0]?.json()).toEqual({ userId: plusPayment.userId });
  const input = screen.getByLabelText("Wompi transaction ID");
  fireEvent.change(input, { target: { value: "partial" } });
  fireEvent.submit(input.closest("form")!);
  expect(screen.getByRole("alert")).toHaveTextContent("UUID");
  expect(requests).toHaveLength(1);
  fireEvent.change(input, {
    target: { value: "00000000-0000-0000-0000-000000000000" },
  });
  fireEvent.submit(input.closest("form")!);
  expect(screen.getByRole("alert")).toHaveTextContent("UUID");
  expect(requests).toHaveLength(1);
  fireEvent.change(input, { target: { value: plusPayment.id } });
  fireEvent.submit(input.closest("form")!);
  await waitFor(() => expect(requests).toHaveLength(2));
  expect(requests[1]?.url).not.toContain(plusPayment.id);
  expect(await requests[1]?.json()).toEqual({
    userId: plusPayment.userId,
    transaction: plusPayment.id,
  });
});
const paymentStaff = {
  userId: "actor",
  role: "Billing",
  permissions: ["self", "payments.read", "payments.refund"],
};
it("keeps transaction filters out of Support and recovers from a failed search", async () => {
  let count = 0;
  await show("/payments", (req) => {
    if (req.url.endsWith("/me"))
      return Response.json({
        userId: "actor",
        role: "Support",
        permissions: ["payments.read"],
      });
    if (!count++) return Response.json({}, { status: 500 });
    return Response.json({ items: [] });
  });
  expect(await screen.findByRole("alert")).toBeVisible();
  expect(screen.queryByLabelText("Wompi transaction ID")).toBeNull();
  fireEvent.change(screen.getByLabelText("Status"), {
    target: { value: "REVIEW" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Filter" }));
  expect(await screen.findByText(/No payments match/)).toBeVisible();
});
it("returns to the same payments page and exact search in memory", async () => {
  const requests: Request[] = [];
  await show("/payments", (req) => {
    if (req.url.endsWith("/me")) return Response.json(paymentStaff);
    if (req.url.endsWith("/search")) {
      requests.push(req);
      return Response.json({ items: [plusPayment], next: plusPayment.id });
    }
    return Response.json(plusPayment);
  });
  const transaction = plusPayment.userId;
  await screen.findByRole("button", { name: "Show older" });
  for (const [label, value] of [
    ["From (UTC)", "2026-01-01"],
    ["To (UTC)", "2026-01-04"],
    ["Mode", "TEST"],
    ["Status", "PAID"],
    ["Wompi transaction ID", transaction],
  ] as const) {
    fireEvent.change(screen.getByLabelText(label), { target: { value } });
  }
  fireEvent.click(screen.getByRole("button", { name: "Filter" }));
  await waitFor(() => expect(requests).toHaveLength(2));
  fireEvent.click(await screen.findByRole("button", { name: "Show older" }));
  await waitFor(() => expect(requests).toHaveLength(3));
  fireEvent.click(await screen.findByRole("link", { name: /View payment/ }));
  fireEvent.click(
    await screen.findByRole("link", { name: "Back to payments" }),
  );
  await screen.findByRole("button", { name: "Show older" });
  expect(screen.getByLabelText("Wompi transaction ID")).toHaveValue(
    transaction,
  );
  expect(screen.getByLabelText("Mode")).toHaveValue("TEST");
  expect(screen.getByLabelText("To (UTC)")).toHaveValue("2026-01-04");
  expect(screen.getByLabelText("From (UTC)")).toHaveValue("2026-01-01");
  expect(screen.getByLabelText("Status")).toHaveValue("PAID");
  expect(await requests.at(-1)?.json()).toEqual({
    mode: "TEST",
    status: "PAID",
    from: "2026-01-01",
    to: "2026-01-04",
    transaction,
    cursor: plusPayment.id,
  });
  expect(requests.every((req) => !req.url.includes(transaction))).toBe(true);
});
it("omits notes on detached orders and invalidates the detail and panel after a refund", async () => {
  let refunded = false;
  let submitted: Request | undefined;
  const client = await show("/payments/" + plusPayment.id, (req) => {
    if (req.url.endsWith("/me")) return Response.json(paymentStaff);
    if (req.url.endsWith("/refund")) {
      submitted = req;
      refunded = true;
      return new Response(null, { status: 204 });
    }
    return Response.json({
      ...plusPayment,
      userId: undefined,
      ...(refunded
        ? { status: "REFUNDED", refunded: account.createdAt }
        : { preview: { late: false, gift: false, moved: 0, version: "v1" } }),
    });
  });
  client.setQueryData([...operations.queryKey], {});
  fireEvent.click(await screen.findByRole("button", { name: "Record refund" }));
  expect(screen.queryByLabelText(/Internal note/)).toBeNull();
  fireEvent.click(screen.getByLabelText(/already issued/));
  fireEvent.click(screen.getByRole("button", { name: "Confirm record" }));
  expect(
    await screen.findByRole("heading", { name: "Refund recorded" }),
  ).toBeVisible();
  expect(await submitted?.json()).not.toHaveProperty("note");
  expect(client.getQueryState(operations.queryKey)?.isInvalidated).toBe(true);
});
