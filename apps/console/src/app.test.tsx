import { setTestFetch } from "./test-request";
import "@testing-library/jest-dom/vitest";
import { afterEach, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider, createMemoryHistory } from "@tanstack/react-router";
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
  render(
    <QueryClientProvider client={new QueryClient()}>
      <LanguageProvider>
        <RouterProvider router={router} />
      </LanguageProvider>
    </QueryClientProvider>,
  );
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
