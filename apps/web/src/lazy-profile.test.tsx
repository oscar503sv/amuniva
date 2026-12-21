import { act, screen, waitFor } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { showLogin } from "./lazy-routes.test-support";

// Keep a fresh module graph here. Hover tests also visit the profile route,
// and clearing mock calls does not evict a previously imported chunk.
const settingsLoaded = vi.hoisted(() => vi.fn());
vi.mock("./features/profile/profile-page", async (importOriginal) => {
  settingsLoaded();
  return importOriginal();
});

it("loads the profile route only on demand and focuses its heading", async () => {
  const router = showLogin();
  await screen.findByRole("heading", { name: "Sign in" });
  expect(settingsLoaded).not.toHaveBeenCalled();
  expect(router.options.defaultPreload).toBe("intent");
  await act(() => router.navigate({ to: "/app/settings/profile" }));
  const heading = await screen.findByRole("heading", {
    name: "Profile",
    level: 1,
  });
  await waitFor(() => expect(heading).toHaveFocus());
  expect(settingsLoaded).toHaveBeenCalledTimes(1);
});
