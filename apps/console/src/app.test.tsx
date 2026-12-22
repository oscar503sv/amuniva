import { setTestFetch } from "./test-request";
import "@testing-library/jest-dom/vitest";
import { afterEach, expect, it, vi } from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider, createMemoryHistory } from "@tanstack/react-router";
import { me } from "./lib/queries";
import { makeRouter } from "./app";
import { LanguageProvider } from "./lib/i18n";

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
    id: "ticket",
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
    if (path.endsWith("/tickets/ticket"))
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
  fireEvent.click(await screen.findByRole("button", { name: "Case" }));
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
  expect(await screen.findByText("Cancelled")).toBeVisible();
});
