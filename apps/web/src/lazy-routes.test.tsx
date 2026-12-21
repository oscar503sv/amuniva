import { createMemoryHistory, RouterProvider } from "@tanstack/react-router";
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { makeRouter } from "./router";

const settingsLoaded = vi.hoisted(() => vi.fn());
vi.mock("./features/profile/profile-page", async (importOriginal) => {
  settingsLoaded();
  return importOriginal();
});
vi.mock("./features/goals/goals-page", () => {
  throw new TypeError(
    "Failed to fetch dynamically imported module: retired.js",
  );
});

const dashboardLoaded = vi.hoisted(() => vi.fn());
vi.mock("./features/dashboard", async (importOriginal) => {
  dashboardLoaded();
  return importOriginal();
});

const renderBudget = vi.hoisted(() => vi.fn());
vi.mock("./features/budgets/budgets", () => ({
  BudgetsPage: () => renderBudget(),
}));

function showLogin() {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () =>
      Response.json({
        displayName: "Ada",
        email: "user@example.test",
        preferredLocale: "en",
        timeZone: "America/El_Salvador",
        emailVerified: false,
        remindersEnabled: false,
      }),
    ),
  );
  const router = makeRouter(
    "en",
    createMemoryHistory({ initialEntries: ["/login"] }),
  );
  render(<RouterProvider router={router} />);
  return router;
}

it("loads the profile route only on demand and focuses its heading", async () => {
  const router = showLogin();
  await screen.findByRole("heading", { name: "Sign in" });
  expect(settingsLoaded).not.toHaveBeenCalled();
  expect(router.options.defaultPreload).toBe("intent");
  await act(() => router.navigate({ to: "/app/settings/profile" }));
  expect(
    await screen.findByRole("heading", { name: "Profile", level: 1 }),
  ).toHaveFocus();
  expect(settingsLoaded).toHaveBeenCalledTimes(1);
});

it("offers a manual reload when the route chunk is unavailable", async () => {
  const router = showLogin();
  await screen.findByRole("heading", { name: "Sign in" });
  await act(() =>
    router.navigate({ to: "/app/goals", search: { create: undefined } }),
  );
  expect(
    await screen.findByRole("button", { name: "Reload page" }),
  ).toBeVisible();
  expect(screen.getByText("This page could not be loaded.")).toBeVisible();
  expect(screen.queryByText(/retired.js/)).not.toBeInTheDocument();
});

it("preloads on repeated hovers without extra profile reads and validates on navigation", async () => {
  const router = showLogin();
  await screen.findByRole("heading", { name: "Sign in" });
  const reads = () =>
    vi
      .mocked(fetch)
      .mock.calls.filter(([path]) => path === "/api/v1/me/profile").length;
  await act(async () => {
    await router.preloadRoute({ to: "/app" });
  });
  expect(dashboardLoaded).toHaveBeenCalledOnce();
  expect(reads()).toBe(0);
  const preload = vi.spyOn(router, "preloadRoute");
  await act(() => router.navigate({ to: "/app/settings/profile" }));
  const home = await screen.findByRole("link", { name: "Back to home" });
  expect(reads()).toBe(1);
  for (let i = 1; i <= 2; i++) {
    fireEvent.mouseEnter(home);
    await waitFor(() => expect(preload).toHaveBeenCalledTimes(i));
    await act(async () => {
      await preload.mock.results.at(-1)?.value;
    });
    fireEvent.mouseLeave(home);
    expect(reads()).toBe(1);
  }
  fireEvent.click(home);
  await waitFor(() => expect(router.state.location.pathname).toBe("/app"));
  await waitFor(() => expect(reads()).toBe(2));
});

it("retries rendering through the router when the module loaded successfully", async () => {
  renderBudget.mockImplementation(() => {
    throw new TypeError("private render failure");
  });
  const router = showLogin();
  await screen.findByRole("heading", { name: "Sign in" });
  await act(() => router.navigate({ to: "/app/budgets" }));
  const retry = await screen.findByRole("button", { name: "Try again" });
  expect(
    screen.getByText("We couldn’t complete the request. Try again."),
  ).toBeVisible();
  expect(screen.queryByText(/private render failure/)).not.toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Reload page" })).toBeNull();
  renderBudget.mockReturnValue(<h1>Recovered budget</h1>);
  const invalidate = vi.spyOn(router, "invalidate");
  fireEvent.click(retry);
  expect(invalidate).toHaveBeenCalledOnce();
  expect(
    await screen.findByRole("heading", { name: "Recovered budget" }),
  ).toBeVisible();
});
