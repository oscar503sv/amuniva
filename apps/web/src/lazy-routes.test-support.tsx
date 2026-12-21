import { createMemoryHistory, RouterProvider } from "@tanstack/react-router";
import { render } from "@testing-library/react";
import { vi } from "vitest";
import { makeRouter } from "./router";

export function showLogin() {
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
