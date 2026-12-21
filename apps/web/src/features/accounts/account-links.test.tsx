import { setTestFetch } from "../movement-form/test-request";
import { createMemoryHistory, RouterProvider } from "@tanstack/react-router";
import { fireEvent, render, screen, within } from "@testing-library/react";
import { expect, it } from "vitest";
import { makeRouter } from "../../router";

const wallet = {
  id: "primary",
  name: "Wallet",
  type: "CASH",
  class: "ASSET",
  status: "ACTIVE",
  balance: "42.60",
  includeInOverview: true,
  currency: "USD",
};
const card = {
  ...wallet,
  id: "card",
  name: "Pacific",
  type: "CREDIT_CARD",
  class: "LIABILITY",
  balance: "12.45",
  creditCard: { color: "plum", paymentDueDay: 9 },
};

async function show(accounts: (typeof wallet)[], locale: "es" | "en" = "en") {
  const reads: string[] = [];
  setTestFetch(async (input, init) => {
    const url = new URL(new Request(input, init).url);
    switch (url.pathname) {
      case "/api/v1/auth/session":
        return Response.json({ userId: "owner" });
      case "/api/v1/me/profile":
        return Response.json({
          preferredLocale: locale,
          timeZone: "America/El_Salvador",
          email: "test@example.test",
        });
      case "/api/v1/spaces":
        return Response.json([
          { id: "household", kind: "HOUSEHOLD", role: "OWNER" },
          {
            id: "personal",
            kind: "PERSONAL",
            role: "OWNER",
            currencyCode: "USD",
          },
        ]);
      case "/api/v1/spaces/personal/accounts":
        reads.push(url.search);
        return Response.json({ accounts });
      default:
        return Response.json({
          items: [],
          transactions: [],
          categories: [],
          budgets: [],
          goals: [],
          obligations: [],
          occurrences: [],
          reminders: [],
          count: 0,
          nextCursor: null,
        });
    }
  });
  const router = makeRouter(
    locale,
    createMemoryHistory({ initialEntries: ["/app"] }),
  );
  await router.load();
  render(<RouterProvider router={router} />);
  return reads;
}

it("shares a single personal ALL read with history and excludes archived and hidden accounts from shortcuts and totals", async () => {
  const reads = await show([
    wallet,
    { ...wallet, id: "hidden", includeInOverview: false },
    { ...wallet, id: "archived", status: "ARCHIVED" },
  ]);
  const assets = await screen.findByText("Assets", { selector: "dt" });
  expect(assets.nextElementSibling).toHaveTextContent("$42.60");
  const list = within(screen.getByRole("list", { name: "Accounts" }));
  expect(list.getAllByRole("link")).toHaveLength(1);
  expect(list.getByRole("link", { name: /Wallet.*42\.60/ })).toHaveAttribute(
    "href",
    "/app/accounts/primary",
  );
  expect(reads).toEqual(["?status=ALL"]);
});

it("reserves a shortcut for a card and carries its color and privacy into the list", async () => {
  await show(
    [
      wallet,
      { ...wallet, id: "two", name: "Diaria", type: "BANK" },
      { ...wallet, id: "three", name: "Efectivo" },
      card,
    ],
    "es",
  );
  const list = within(await screen.findByRole("list", { name: "Cuentas" }));
  expect(list.getAllByRole("link")).toHaveLength(3);
  const shortcut = list.getByRole("link", {
    name: /Pacific.*Tarjeta de crédito/,
  });
  expect(shortcut).toHaveAttribute("href", "/app/accounts/card");
  expect(shortcut.querySelector("[data-card-color]")).toHaveAttribute(
    "data-card-color",
    "plum",
  );
  expect(shortcut).toHaveTextContent("$12.45");
  fireEvent.click(screen.getByRole("button", { name: "Ocultar cifras" }));
  expect(shortcut.outerHTML).not.toContain("12.45");
  fireEvent.click(screen.getByRole("link", { name: "Ver todas" }));
  const tile = await screen.findByRole("link", {
    name: /Pacific.*Día de pago/,
  });
  expect(tile).toHaveAttribute("data-card-color", "plum");
  expect(tile).toHaveAccessibleName(/Importe oculto/);
  expect(tile.outerHTML).not.toContain("12.45");
  expect(tile.querySelector("[style]")).toBeNull();
});

it("distinguishes a credit balance from an amount owed and falls back to green", async () => {
  const credit = { ...card, balance: "-5.00", creditCard: null };
  await show([credit]);
  const shortcut = await screen.findByRole("link", {
    name: /Pacific.*Credit balance/,
  });
  expect(shortcut).toHaveTextContent("$5.00");
  expect(shortcut).not.toHaveTextContent("-$5.00");
  expect(shortcut.querySelector("[data-card-color]")).toHaveAttribute(
    "data-card-color",
    "green",
  );
});
