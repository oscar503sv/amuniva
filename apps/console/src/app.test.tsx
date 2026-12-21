import { setTestFetch } from "./test-request";
import "@testing-library/jest-dom/vitest";
import { afterEach, expect, it, vi } from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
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
) {
  return show("/users", (req) => {
    const path = new URL(req.url).pathname;
    if (path.endsWith("/me"))
      return Response.json({
        userId: "actor",
        permissions: ["self", ...permissions],
      });
    requests.push(req);
    if (path.endsWith("/users/search")) return Response.json(result);
    if (path.endsWith("/households/search"))
      return Response.json({
        householdId: "home",
        name: "Casa",
        createdAt: account.createdAt,
        members: [
          { role: "MEMBER", status: "LEFT", joinedAt: account.createdAt },
        ],
      });
    if (path.endsWith("/resend-verification"))
      return Response.json(
        {},
        { status: 429, headers: { "Retry-After": "1800" } },
      );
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
