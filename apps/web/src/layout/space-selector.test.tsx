import { setTestFetch } from "../features/movement-form/test-request";
import type { ApiSchemas } from "@amuniva/api-client";
import { createMemoryHistory, RouterProvider } from "@tanstack/react-router";
import { fireEvent, render, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { spaceContextForPath } from "../lib/space-context";
import { makeRouter } from "../router";

const personalId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a1";
const householdId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a0";

const personal: ApiSchemas["Space"] = {
  id: personalId,
  kind: "PERSONAL",
  role: "OWNER",
  currencyCode: "USD",
  name: "Personal",
};
const household = (role: "ADMIN" | "MEMBER"): ApiSchemas["Space"] => ({
  id: householdId,
  kind: "HOUSEHOLD",
  role,
  currencyCode: "USD",
  name: "Casa Luna",
});

function show({
  path = "/app",
  locale = "en",
  home,
  pending = 0,
}: {
  path?: string;
  locale?: "es" | "en";
  home?: ApiSchemas["Space"];
  pending?: number;
} = {}) {
  setTestFetch(async (input, init) => {
    const request =
      typeof input === "string" ? new Request(input, init) : (input as Request);
    const { pathname } = new URL(request.url);
    if (request.method === "GET") {
      switch (pathname) {
        case "/api/v1/me/profile":
          return Response.json({
            email: "fixture@example.test",
            displayName: null,
            preferredLocale: locale,
            timeZone: "America/El_Salvador",
            remindersEnabled: true,
            emailVerified: true,
          });
        case "/api/v1/spaces":
          return Response.json(home ? [personal, home] : [personal]);
        case "/api/v1/household-invitations":
          return Response.json(
            Array.from({ length: pending }, (_, index) => ({
              id: `0193d88a-9e4b-7ade-9856-a9c7ba23e7b${index}`,
              householdName: "Casa Sol",
              inviterName: "Ana",
              expiresAt: "2099-01-01T00:00:00Z",
            })),
          );
        case `/api/v1/spaces/${personalId}/reminders`:
          return Response.json({ reminders: [], count: 0, nextCursor: null });
        case `/api/v1/spaces/${personalId}/accounts`:
          return Response.json({ accounts: [] });
        case `/api/v1/spaces/${personalId}/categories`:
          return Response.json({ categories: [] });
        case `/api/v1/spaces/${householdId}/members`:
          return Response.json([]);
        case `/api/v1/spaces/${householdId}/invitations`:
          return Response.json([]);
      }
    }
    return Response.json(
      {
        error: { code: "NOT_FOUND", message: "x", requestId: "t", details: {} },
      },
      { status: 404 },
    );
  });
  const router = makeRouter(
    locale,
    createMemoryHistory({ initialEntries: [path] }),
  );
  render(<RouterProvider router={router} />);
  return router;
}

const selector = () => screen.findByRole("navigation", { name: "Space" });
const menu = () => screen.findByRole("navigation", { name: "Main navigation" });

describe("spaceContextForPath", () => {
  it.each([
    ["/app", "personal"],
    ["/app/accounts", "personal"],
    ["/app/movements/new", "personal"],
    ["/app/settings/profile", "personal"],
    ["/app/household", "household"],
    ["/app/household/", "household"],
    ["/app/household/members", "household"],
    ["/app/householdish", "personal"],
    ["/household-invitations", "household"],
  ])("%s → %s", (path, expected) => {
    expect(spaceContextForPath(path)).toBe(expected);
  });
});

describe("space selector", () => {
  it("reflects a personal route and shows the personal menu", async () => {
    show({ path: "/app/accounts", home: household("ADMIN") });
    const spaces = within(await selector());
    expect(spaces.getByRole("link", { name: "My space" })).toHaveAttribute(
      "aria-current",
      "true",
    );
    expect(
      spaces.getByRole("link", { name: "Our household" }),
    ).not.toHaveAttribute("aria-current");
    const items = within(await menu());
    for (const name of ["Home", "Activity", "Accounts", "Budgets", "Goals"]) {
      expect(items.getByRole("link", { name })).toBeVisible();
    }
    expect(
      await screen.findByRole("heading", { level: 1, name: "Accounts" }),
    ).toBeVisible();
    expect(screen.getByText("Current space:").parentElement).toHaveTextContent(
      "My space",
    );
    expect(
      items.queryByRole("link", { name: "Household overview" }),
    ).toBeNull();
  });

  it("reflects the household route and hides personal links", async () => {
    show({ path: "/app/household", home: household("MEMBER") });
    const spaces = within(await selector());
    expect(spaces.getByRole("link", { name: "Our household" })).toHaveAttribute(
      "aria-current",
      "true",
    );
    expect(spaces.getByRole("link", { name: "My space" })).not.toHaveAttribute(
      "aria-current",
    );
    const items = within(await menu());
    expect(
      await items.findByRole("link", { name: "Household overview" }),
    ).toHaveAttribute("aria-current", "page");
    expect(items.getByRole("link", { name: "Settings" })).toBeVisible();
    for (const name of ["Home", "Activity", "Accounts", "Budgets", "Goals"]) {
      expect(items.queryByRole("link", { name })).toBeNull();
    }
    expect(items.queryByRole("link", { name: "Payments" })).toBeNull();
    expect(items.queryByRole("link", { name: "Invitations" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Reminders" })).toBeNull();
    expect(
      await screen.findByText("Casa Luna", { selector: ".page-header__space" }),
    ).toBeVisible();
  });

  it("navigates between spaces from the selector", async () => {
    const router = show({ path: "/app/accounts", home: household("ADMIN") });
    fireEvent.click(
      within(await selector()).getByRole("link", { name: "Our household" }),
    );
    expect(
      await screen.findByRole("link", { name: "Household overview" }),
    ).toBeVisible();
    expect(router.state.location.pathname).toBe("/app/household");
    expect(
      within(await selector()).getByRole("link", { name: "Our household" }),
    ).toHaveAttribute("aria-current", "true");

    fireEvent.click(
      within(await selector()).getByRole("link", { name: "My space" }),
    );
    expect(await screen.findByRole("link", { name: "Accounts" })).toBeVisible();
    expect(router.state.location.pathname).toBe("/app");
    expect(
      within(await selector()).getByRole("link", { name: "My space" }),
    ).toHaveAttribute("aria-current", "true");
  });

  it("sends people without a household to the household page", async () => {
    show({ path: "/app" });
    const link = within(await selector()).getByRole("link", {
      name: "Our household",
    });
    expect(link).toHaveAttribute("href", "/app/household");
    fireEvent.click(link);
    expect(
      await within(await menu()).findByRole("link", {
        name: "Create or join a household",
      }),
    ).toHaveAttribute("aria-current", "page");
    expect(
      await screen.findByText("You don’t belong to a household yet."),
    ).toBeVisible();
  });

  it("flags pending invitations without leaving the personal space", async () => {
    show({ path: "/app", pending: 2 });
    expect(
      await within(await selector()).findByRole("link", {
        name: /Our household.*2 pending invitations/,
      }),
    ).toBeVisible();
    expect(
      within(await selector()).getByRole("link", { name: "My space" }),
    ).toHaveAccessibleName("My space");
  });

  it("uses the singular label and lists invitations for invitees", async () => {
    show({ path: "/app/household", pending: 1 });
    expect(
      await within(await selector()).findByRole("link", {
        name: /Our household.*1 pending invitation$/,
      }),
    ).toBeVisible();
    const invitations = await within(await menu()).findByRole("link", {
      name: /Invitations.*1 pending invitation/,
    });
    expect(invitations).toHaveAttribute(
      "href",
      "/app/household#my-invitations",
    );
  });

  it("offers the invitations entry to admins and marks no indicator without pending", async () => {
    show({ path: "/app/household", home: household("ADMIN") });
    const invitations = await within(await menu()).findByRole("link", {
      name: "Invitations",
    });
    expect(invitations).toHaveAttribute(
      "href",
      "/app/household#household-invitations",
    );
    expect(
      within(await selector()).getByRole("link", { name: "Our household" }),
    ).toHaveAccessibleName("Our household");
    expect(document.querySelector(".space-selector__dot")).toBeNull();
  });

  it("localizes the selector and the context header", async () => {
    show({ path: "/app", locale: "es", home: household("ADMIN") });
    const spaces = within(
      await screen.findByRole("navigation", { name: "Espacio" }),
    );
    expect(spaces.getByRole("link", { name: "Mi espacio" })).toHaveAttribute(
      "aria-current",
      "true",
    );
    expect(spaces.getByRole("link", { name: "Nuestro hogar" })).toBeVisible();
    expect(await screen.findByText("Espacio actual:")).toBeInTheDocument();
  });
});

describe("movement entry context", () => {
  it("states that the movement goes to the private personal space", async () => {
    show({ path: "/app/movements/new" });
    expect(await screen.findByText("My space · Private")).toBeVisible();
    expect(screen.getByText("Only you can see this movement.")).toBeVisible();
    expect(
      within(await selector()).getByRole("link", { name: "My space" }),
    ).toHaveAttribute("aria-current", "true");
  });

  it("keeps the same statement when opened from the household space", async () => {
    show({ path: "/app/household", home: household("ADMIN") });
    fireEvent.click(
      await screen.findByRole("link", { name: "New transaction" }),
    );
    expect(await screen.findByText("My space · Private")).toBeVisible();
    expect(screen.getByText("Only you can see this movement.")).toBeVisible();
    expect(
      within(await selector()).getByRole("link", { name: "My space" }),
    ).toHaveAttribute("aria-current", "true");
  });

  it("is available in Spanish", async () => {
    show({ path: "/app/movements/new", locale: "es" });
    expect(await screen.findByText("Mi espacio · Privado")).toBeVisible();
    expect(screen.getByText("Solo tú ves este movimiento.")).toBeVisible();
  });
});
