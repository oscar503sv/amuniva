import { RouterProvider } from "@tanstack/react-router";
import { render } from "@testing-library/react";
import type { makeRouter } from "./router";

// Resolve the initial lazy route before starting Testing Library's assertions.
// Component queries still run on mount. Tests of route loading itself mount directly.
export async function renderRoute(router: ReturnType<typeof makeRouter>) {
  await router.load();
  return render(<RouterProvider router={router} />);
}
