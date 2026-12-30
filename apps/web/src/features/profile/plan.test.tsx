import { setTestFetch } from "../movement-form/test-request";
import { createMemoryHistory } from "@tanstack/react-router";
import { act, screen, waitFor } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { spacePlanKey } from "../../lib/queries/plan";
import { renderRoute } from "../../render-route.test-support";
import { makeRouter } from "../../router";

const profile = {
  displayName: "Ada",
  email: "user@example.test",
  preferredLocale: "en",
  timeZone: "America/El_Salvador",
  emailVerified: true,
  remindersEnabled: true,
  householdEmails: true,
  marketingEmails: false,
  avatarIcon: null,
  avatarColor: null,
  weekStart: "MONDAY",
  hideAmountsByDefault: false,
};

it("only shows personal plan usage after enforcement is enabled", async () => {
  const id = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a1";
  let mode: "beta" | "unavailable" | "active" = "beta";
  const fetch = vi.fn(async (input: Request | string) => {
    const url = typeof input === "string" ? input : input.url;
    if (url.endsWith("/spaces"))
      return Response.json([
        {
          id,
          role: "OWNER",
          kind: "PERSONAL",
          currencyCode: "USD",
          name: "Personal",
        },
      ]);
    if (url.endsWith(`/spaces/${id}/plan`)) {
      if (mode === "unavailable") return new Response(null, { status: 500 });
      return Response.json({
        name: "FREE",
        version: 1,
        enforced: mode === "active",
        usage: [{ resource: "accounts", used: 5, limit: 5 }],
      });
    }
    return Response.json(profile);
  });
  setTestFetch(async (input) => fetch(input as Request));
  vi.stubGlobal("fetch", fetch);
  const router = makeRouter(
    "en",
    createMemoryHistory({ initialEntries: ["/app/settings/profile"] }),
  );
  await renderRoute(router);
  const { queryClient } = router.options.context;
  const queryKey = spacePlanKey(id);
  await waitFor(() =>
    expect(queryClient.getQueryState(queryKey)?.status).toBe("success"),
  );
  expect(screen.queryByText(/Plan ·|Limit reached/)).toBeNull();
  mode = "unavailable";
  await act(() => queryClient.invalidateQueries({ queryKey }));
  expect(screen.queryByText(/Plan ·|Try again|Limit reached/)).toBeNull();
  mode = "active";
  await act(() => queryClient.invalidateQueries({ queryKey }));
  expect(await screen.findByText("Plan · Free")).toBeVisible();
  expect(screen.getByText(/5 \/ 5/)).toBeVisible();
  expect(screen.getByText(/Limit reached/)).toBeVisible();
  expect(screen.queryByRole("link", { name: "Amuniva Plus" })).toBeNull();
});
