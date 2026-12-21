import { setTestFetch } from "../features/movement-form/test-request";
import type { ApiSchemas } from "@amuniva/api-client";
import { createMemoryHistory } from "@tanstack/react-router";
import { renderRoute } from "../render-route.test-support";
import { focusManager } from "@tanstack/react-query";
import {
  act,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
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

async function show({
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
  let currentHome = home;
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
          return Response.json(
            currentHome ? [personal, currentHome] : [personal],
          );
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
  await renderRoute(router);
  return {
    router,
    leaveHousehold() {
      currentHome = undefined;
    },
  };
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
    await show({ path: "/app/accounts", home: household("ADMIN") });
    const spaces = within(await selector());
    expect(spaces.getByRole("link", { name: "My space" })).toHaveAttribute(
      "aria-current",
      "true",
    );
    expect(spaces.getByRole("link", { name: "Household" })).not.toHaveAttribute(
      "aria-current",
    );
    const items = within(await menu());
    for (const name of [
      "My space",
      "Activity",
      "Accounts",
      "Budgets",
      "Goals",
    ]) {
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

  it("gives the household its own icon, distinct from both My space links", async () => {
    await show({ path: "/app", home: household("ADMIN") });
    const spaces = within(await selector());
    const iconPath = (link: HTMLElement) =>
      link.querySelector("svg path")?.getAttribute("d");
    const householdIcon = iconPath(
      spaces.getByRole("link", { name: "Household" }),
    );
    expect(householdIcon).toBeTruthy();
    expect(householdIcon).not.toBe(
      iconPath(within(await menu()).getByRole("link", { name: "My space" })),
    );
    expect(householdIcon).not.toBe(
      iconPath(spaces.getByRole("link", { name: "My space" })),
    );
  });

  it("reflects the household route and hides personal links", async () => {
    await show({ path: "/app/household", home: household("MEMBER") });
    const spaces = within(await selector());
    expect(spaces.getByRole("link", { name: "Household" })).toHaveAttribute(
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
    fireEvent.click(screen.getByLabelText(/Account menu/));
    expect(
      screen.getByRole("menuitem", { name: "Profile and preferences" }),
    ).toHaveAttribute("href", "/app/settings/profile");
    for (const name of [
      "My space",
      "Activity",
      "Accounts",
      "Budgets",
      "Goals",
    ]) {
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
    const { router } = await show({
      path: "/app/accounts",
      home: household("ADMIN"),
    });
    fireEvent.click(
      within(await selector()).getByRole("link", { name: "Household" }),
    );
    expect(
      await screen.findByRole("link", { name: "Household overview" }),
    ).toBeVisible();
    expect(router.state.location.pathname).toBe("/app/household");
    expect(
      within(await selector()).getByRole("link", { name: "Household" }),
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
    await show({ path: "/app" });
    const link = within(await selector()).getByRole("link", {
      name: "Household",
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
    await show({ path: "/app", pending: 2 });
    expect(
      await within(await selector()).findByRole("link", {
        name: /Household.*2 pending invitations/,
      }),
    ).toBeVisible();
    expect(
      within(await selector()).getByRole("link", { name: "My space" }),
    ).toHaveAccessibleName("My space");
  });

  it("links the received-invitations counter to the received list", async () => {
    await show({ path: "/app/household", pending: 1 });
    expect(
      await within(await selector()).findByRole("link", {
        name: /Household.*1 pending invitation$/,
      }),
    ).toBeVisible();
    const items = within(await menu());
    const received = await items.findByRole("link", {
      name: /Pending invitations.*1 pending invitation/,
    });
    expect(received).toHaveAttribute("href", "/app/household#my-invitations");
    expect(items.queryByRole("link", { name: "Invite members" })).toBeNull();
  });

  it("gives admins a separate entry for sent invitations without the received counter", async () => {
    await show({ path: "/app/household", home: household("ADMIN") });
    const invite = await within(await menu()).findByRole("link", {
      name: "Invite members",
    });
    expect(invite).toHaveAttribute(
      "href",
      "/app/household#household-invitations",
    );
    expect(invite).toHaveAccessibleName("Invite members");
    expect(
      within(await menu()).queryByRole("link", { name: /Pending invitations/ }),
    ).toBeNull();
    expect(document.querySelector(".space-selector__dot")).toBeNull();
  });

  it("keeps the counter on the received entry when an admin also has pending invitations", async () => {
    await show({
      path: "/app/household",
      home: household("ADMIN"),
      pending: 2,
    });
    const items = within(await menu());
    expect(
      await items.findByRole("link", {
        name: /Pending invitations.*2 pending invitations/,
      }),
    ).toHaveAttribute("href", "/app/household#my-invitations");
    const invite = items.getByRole("link", { name: "Invite members" });
    expect(invite).toHaveAttribute(
      "href",
      "/app/household#household-invitations",
    );
    expect(invite.querySelector(".sidebar-count")).toBeNull();
    const received = items.getByRole("link", { name: /Pending invitations/ });
    const path = (link: HTMLElement) =>
      link.querySelector("svg path")?.getAttribute("d");
    expect(path(invite)).toBeTruthy();
    expect(path(invite)).not.toBe(path(received));
  });

  it("localizes the selector and the context header", async () => {
    await show({ path: "/app", locale: "es", home: household("ADMIN") });
    const spaces = within(
      await screen.findByRole("navigation", { name: "Espacio" }),
    );
    expect(spaces.getByRole("link", { name: "Mi espacio" })).toHaveAttribute(
      "aria-current",
      "true",
    );
    expect(spaces.getByRole("link", { name: "Hogar" })).toBeVisible();
    expect(await screen.findByText("Espacio actual:")).toBeInTheDocument();
  });
});

describe("movement entry context", () => {
  it("states that the movement goes to the private personal space", async () => {
    await show({ path: "/app/movements/new" });
    expect(await screen.findByText("My space · Private")).toBeVisible();
    expect(screen.getByText("Only you can see this movement.")).toBeVisible();
    expect(
      within(await selector()).getByRole("link", { name: "My space" }),
    ).toHaveAttribute("aria-current", "true");
  });

  it("keeps the same statement when opened from the household space", async () => {
    await show({ path: "/app/household", home: household("ADMIN") });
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
    await show({ path: "/app/movements/new", locale: "es" });
    expect(await screen.findByText("Mi espacio · Privado")).toBeVisible();
    expect(screen.getByText("Solo tú ves este movimiento.")).toBeVisible();
  });
});

describe("anchor focus", () => {
  beforeEach(() => {
    Object.defineProperties(HTMLDialogElement.prototype, {
      showModal: {
        configurable: true,
        value(this: HTMLDialogElement) {
          this.open = true;
        },
      },
      close: {
        configurable: true,
        value(this: HTMLDialogElement) {
          this.open = false;
        },
      },
    });
  });

  it("moves focus to the received-invitations heading", async () => {
    await show({
      path: "/app/household",
      home: household("ADMIN"),
      pending: 1,
    });
    fireEvent.click(
      await within(await menu()).findByRole("link", {
        name: /Pending invitations/,
      }),
    );
    await waitFor(() =>
      expect(
        screen.getByRole("heading", { level: 3, name: "Pending invitations" }),
      ).toHaveFocus(),
    );
  });

  it("moves focus to the sent-invitations heading", async () => {
    await show({ path: "/app/household", home: household("ADMIN") });
    fireEvent.click(
      await within(await menu()).findByRole("link", {
        name: "Invite members",
      }),
    );
    await waitFor(() =>
      expect(
        screen.getByRole("heading", { level: 3, name: "Invitations" }),
      ).toHaveFocus(),
    );
  });

  it("focuses the heading when the page opens with the hash and the section loads later", async () => {
    await show({
      path: "/app/household#my-invitations",
      home: household("ADMIN"),
      pending: 1,
    });
    const heading = await screen.findByRole("heading", {
      level: 3,
      name: "Pending invitations",
    });
    await waitFor(() => expect(heading).toHaveFocus());
  });

  it("closes the mobile drawer and focuses the target instead of the menu button", async () => {
    vi.stubGlobal(
      "matchMedia",
      vi.fn((query: string) => ({
        matches: query === "(width < 768px)",
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
      })),
    );
    await show({ path: "/app/household", home: household("ADMIN") });
    const trigger = await screen.findByRole("button", {
      name: "Open navigation",
    });
    fireEvent.click(trigger);
    const drawer = screen.getByRole("dialog", { name: "Main navigation" });
    fireEvent.click(
      await within(drawer).findByRole("link", { name: "Invite members" }),
    );
    expect(drawer).not.toHaveAttribute("open");
    await waitFor(() =>
      expect(
        screen.getByRole("heading", { level: 3, name: "Invitations" }),
      ).toHaveFocus(),
    );
    expect(trigger).not.toHaveFocus();
  });
});

describe("household membership refresh", () => {
  it("revalidates spaces only in the household context", async () => {
    const { router } = await show({ path: "/app", home: household("ADMIN") });
    const spaces = () =>
      router.options.context.queryClient
        .getQueryCache()
        .find({ queryKey: ["spaces"] })
        ?.observers.map((observer) => observer.options.refetchInterval);
    await within(await selector()).findByRole("link", { name: "My space" });
    expect(spaces()).not.toContain(60_000);
    fireEvent.click(
      within(await selector()).getByRole("link", { name: "Household" }),
    );
    await within(await menu()).findByRole("link", {
      name: "Household overview",
    });
    expect(spaces()).toContain(60_000);
  });

  it("returns to the personal space when the next response drops the household", async () => {
    const { leaveHousehold, router } = await show({
      path: "/app/household",
      home: household("ADMIN"),
    });
    const items = within(await menu());
    expect(
      await items.findByRole("link", { name: "Household overview" }),
    ).toBeVisible();
    expect(items.getByRole("link", { name: "Invite members" })).toBeVisible();
    expect(
      await screen.findByText("Casa Luna", { selector: ".page-header__space" }),
    ).toBeVisible();

    leaveHousehold();
    act(() => {
      focusManager.setFocused(false);
      focusManager.setFocused(true);
    });

    await waitFor(() => expect(router.state.location.pathname).toBe("/app"));
    expect(
      await screen.findByText("You no longer belong to this household."),
    ).toHaveAttribute("role", "status");
    expect(items.queryByRole("link", { name: "Invite members" })).toBeNull();
    expect(
      items.queryByRole("link", { name: "Household overview" }),
    ).toBeNull();
    fireEvent.click(
      within(await selector()).getByRole("link", { name: "Household" }),
    );
    expect(
      await screen.findByText("You don’t belong to a household yet."),
    ).toBeVisible();
    expect(screen.queryByText("Casa Luna")).toBeNull();
    expect(
      screen.queryByRole("button", { name: "Rename household" }),
    ).toBeNull();
  });
});
