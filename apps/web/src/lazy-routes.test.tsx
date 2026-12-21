import { createMemoryHistory, RouterProvider } from "@tanstack/react-router";
import { act, render, screen } from "@testing-library/react";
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
