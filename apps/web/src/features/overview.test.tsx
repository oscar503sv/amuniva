import { webcrypto } from "node:crypto";
import { setTestFetch } from "./movement-form/test-request";
import { createMemoryHistory } from "@tanstack/react-router";
import {
  cleanup,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { makeRouter } from "../router";
import { renderRoute } from "../render-route.test-support";

const wallet = {
  id: "cash",
  name: "Private wallet",
  type: "CASH",
  class: "ASSET",
  currency: "USD",
  balance: "567.89",
  status: "ACTIVE",
  includeInOverview: true,
};
const personal = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a0";
const region = { name: "First steps" };
const empty = "No accounts are included in the overview.";

async function show({
  spaceId = personal,
  accounts = [],
  transactions = [],
  periods = [],
  household = false,
  locale = "en",
  intercept,
}: {
  spaceId?: string;
  accounts?: (typeof wallet)[];
  transactions?: string[];
  periods?: string[];
  household?: boolean;
  locale?: "en" | "es";
  intercept?: (url: URL) => Response | Promise<Response> | undefined;
} = {}) {
  const calls: URL[] = [];
  const base = "/api/v1/spaces/" + spaceId;
  setTestFetch(async (input, init) => {
    const url = new URL(new Request(input, init).url);
    calls.push(url);
    const override = intercept?.(url);
    if (override) return override;
    const query = url.searchParams;
    switch (url.pathname) {
      case "/api/v1/auth/session":
        return Response.json({ userId: "owner" });
      case "/api/v1/me/profile":
        return Response.json({
          preferredLocale: locale,
          timeZone: "America/El_Salvador",
          email: "owner@example.test",
        });
      case "/api/v1/spaces":
        return Response.json([
          { id: spaceId, kind: "PERSONAL", role: "OWNER", currencyCode: "USD" },
          ...(household
            ? [
                {
                  id: "shared",
                  name: "Private home",
                  kind: "HOUSEHOLD",
                  role: "MEMBER",
                },
              ]
            : []),
        ]);
      case base + "/accounts":
        return Response.json({ accounts });
      case base + "/transactions":
        return Response.json({
          transactions: query.has("type")
            ? transactions.map((type) => ({ type }))
            : [],
          nextCursor: null,
        });
      case base + "/budgets":
        return Response.json({
          budgets: periods
            .filter(
              (period) =>
                period >= query.get("from")! && period <= query.get("to")!,
            )
            .map((period) => ({ period })),
        });
      default:
        return Response.json({
          items: [],
          categories: [],
          goals: [],
          reminders: [],
          count: 0,
          obligations: [],
          occurrences: [],
          nextCursor: null,
        });
    }
  });
  const router = makeRouter(
    locale,
    createMemoryHistory({ initialEntries: ["/app"] }),
  );
  await renderRoute(router);
  return { calls, client: router.options.context.queryClient };
}

beforeEach(() => {
  vi.stubGlobal("crypto", webcrypto);
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date("2027-01-01T01:00:00Z"));
});
afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

async function list() {
  const card = await screen.findByRole("region", region);
  const rows = within(card).getAllByRole("listitem");
  expect(rows).toHaveLength(4);
  expect(card).not.toHaveTextContent(
    /567\.89|Private wallet|Private home|owner@/,
  );
  return rows;
}

it("shows one actionable start, no dead end or empty widgets, and restores them on hide", async () => {
  const { calls } = await show();
  const rows = await list();
  expect(rows[0]).toHaveTextContent("Add your first account");
  expect(rows[0]).toHaveTextContent(/never connects to your bank/);
  expect(rows[0]).toHaveAttribute("aria-current", "step");
  expect(within(rows[0]!).getByRole("link")).toHaveAttribute(
    "href",
    "/app/accounts",
  );
  expect(rows[1]).toHaveTextContent(/need an active/);
  expect(within(rows[1]!).queryByRole("link")).toBeNull();
  expect(within(rows[2]!).getByRole("link")).toHaveAttribute(
    "href",
    "/app/budgets",
  );
  expect(within(rows[3]!).getByRole("link")).toHaveAttribute(
    "href",
    "/app/household",
  );
  expect(rows[3]).toHaveTextContent(/Optional.*personal accounts stay private/);
  expect(
    calls.filter((u) => u.pathname.endsWith("/accounts")).map((u) => u.search),
  ).toEqual(["?status=ALL"]);
  expect(screen.queryByText(empty)).toBeNull();
  const headings = [
    "This month's budget",
    "Upcoming payments",
    "Recent transactions",
    "Featured goal",
  ];
  for (const name of headings)
    expect(screen.queryByRole("heading", { name })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Hide first steps" }));
  expect(await screen.findByText(empty)).toBeVisible();
  expect(screen.getByRole("heading", { level: 1 })).toHaveFocus();
  for (const name of headings)
    expect(await screen.findByRole("heading", { name })).toBeVisible();
});

it.each([true, false])(
  "counts an account even with includeInOverview=%s, but not its opening or an adjustment",
  async (includeInOverview) => {
    const { calls } = await show({
      accounts: [{ ...wallet, includeInOverview }],
      transactions: ["ADJUSTMENT"],
    });
    const rows = await list();
    expect(rows[0]).toHaveTextContent("Done");
    expect(rows[1]).toHaveAttribute("aria-current", "step");
    expect(within(rows[1]!).getByRole("link")).toHaveAttribute(
      "href",
      "/app/movements/new",
    );
    expect(
      calls
        .filter(
          (u) =>
            u.pathname.endsWith("/transactions") && u.searchParams.has("type"),
        )
        .map((u) => Object.fromEntries(u.searchParams)),
    ).toEqual([{ type: "INCOME,EXPENSE", limit: "1" }]);
  },
);

it.each(["EXPENSE", "INCOME"])(
  "counts a real %s independently of other steps",
  async (type) => {
    await show({ transactions: [type] });
    const rows = await list();
    expect(rows[0]).toHaveTextContent("Next step");
    expect(rows[1]).toHaveTextContent("Done");
    expect(rows[2]).toHaveTextContent("Pending");
  },
);

it("counts an archived account without offering to spend from it", async () => {
  await show({ accounts: [{ ...wallet, status: "ARCHIVED" }] });
  const rows = await list();
  expect(rows[0]).toHaveTextContent("Done");
  expect(within(rows[1]!).queryByRole("link")).toBeNull();
  expect(rows[1]).toHaveTextContent(/active/);
  expect(rows[2]).toHaveAttribute("aria-current", "step");
  expect(screen.getByText(empty)).toBeVisible();
});

it.each(["2026-11", "2020-01", "2027-12"])(
  "finds a budget only in %s in bounded personal ranges",
  async (period) => {
    const { calls } = await show({ periods: [period] });
    const rows = await list();
    expect(rows[2]).toHaveTextContent("Done");
    const ranges = calls.filter((u) => u.pathname.endsWith("/budgets"));
    expect(ranges[0]?.searchParams.get("from")).toBe("2026-12");
    for (const url of ranges) {
      expect(url.pathname).toBe("/api/v1/spaces/" + personal + "/budgets");
      const from = new Date(url.searchParams.get("from") + "-01Z");
      from.setUTCMonth(from.getUTCMonth() + 24);
      expect(url.searchParams.get("to")! < from.toISOString().slice(0, 7)).toBe(
        true,
      );
    }
  },
);

it("recognizes an invited member and renders Spanish copy", async () => {
  await show({ household: true, locale: "es" });
  const card = await screen.findByRole("region", { name: "Primeros pasos" });
  expect(card).toHaveTextContent("Agrega tu primera cuenta");
  expect(card).toHaveTextContent("Registra un gasto o un ingreso");
  expect(card).toHaveTextContent("Crea tu presupuesto del mes");
  expect(card).toHaveTextContent("Opcional · Hecho");
  expect(card).toHaveTextContent(
    "Tus cuentas personales siguen siendo privadas.",
  );
  expect(card).not.toHaveTextContent("Private home");
});

it("exits with an older monthly budget even without a household", async () => {
  const { client } = await show({
    accounts: [wallet],
    transactions: ["INCOME"],
    periods: ["2026-11"],
  });
  await screen.findByText("There are no transactions to show.");
  await waitFor(() => expect(client.isFetching()).toBe(0));
  expect(screen.queryByRole("region", region)).toBeNull();
  expect(
    screen.getByText("You don't have a budget for this month yet."),
  ).toBeVisible();
});

it("remembers only the dismissal per owner and skips progress reads on return", async () => {
  await show();
  fireEvent.click(
    await screen.findByRole("button", { name: "Hide first steps" }),
  );
  const stored = Object.entries(localStorage).filter(([key]) =>
    key.startsWith("amuniva.first-steps."),
  );
  expect(stored).toEqual([[expect.any(String), "hidden"]]);
  expect(JSON.stringify(stored)).not.toMatch(/owner|example|0193d88a/);
  cleanup();
  const { calls } = await show();
  expect(await screen.findByText(empty)).toBeVisible();
  expect(screen.queryByRole("region", region)).toBeNull();
  expect(calls.some((u) => u.searchParams.has("type"))).toBe(false);
  cleanup();
  await show({ spaceId: "another-personal-space" });
  expect(await screen.findByRole("region", region)).toBeVisible();
});

it.each(["getItem", "setItem"] as const)(
  "allows dismissal when storage %s throws",
  async (method) => {
    vi.spyOn(Storage.prototype, method).mockImplementation(() => {
      throw new Error("Storage unavailable");
    });
    await show();
    fireEvent.click(
      await screen.findByRole("button", { name: "Hide first steps" }),
    );
    expect(await screen.findByText(empty)).toBeVisible();
    expect(screen.queryByRole("region", region)).toBeNull();
  },
);

it.each(["transactions", "budgets"])(
  "waits for %s and restores regular cards on auxiliary failure",
  async (resource) => {
    let finish!: (response: Response) => void;
    const pending = new Promise<Response>((resolve) => {
      finish = resolve;
    });
    const { calls } = await show({
      intercept: (url) =>
        url.pathname.endsWith("/" + resource) &&
        (url.searchParams.has("type") ||
          url.searchParams.get("from") !== url.searchParams.get("to"))
          ? pending
          : undefined,
    });
    await waitFor(() =>
      expect(calls.some((u) => u.pathname.endsWith("/" + resource))).toBe(true),
    );
    expect(screen.queryByRole("region", region)).toBeNull();
    expect(screen.queryByText(empty)).toBeNull();
    expect(screen.queryByText("Recent transactions")).toBeNull();
    finish(new Response(null, { status: 503 }));
    expect(await screen.findByText(empty)).toBeVisible();
    expect(
      await screen.findByText("There are no transactions to show."),
    ).toBeVisible();
    expect(screen.queryByRole("region", region)).toBeNull();
  },
);

it("remembers a finished guide and skips its progress reads on return", async () => {
  const finished = {
    accounts: [wallet],
    transactions: ["EXPENSE"],
    periods: ["2026-12"],
  };
  const first = await show(finished);
  await waitFor(() =>
    expect(first.calls.some((u) => u.searchParams.has("type"))).toBe(true),
  );
  await waitFor(() => expect(localStorage).toHaveLength(1));
  expect(screen.queryByRole("region", region)).toBeNull();
  cleanup();
  const { calls } = await show(finished);
  expect(
    await screen.findByRole("heading", { name: "Recent transactions" }),
  ).toBeVisible();
  expect(screen.queryByRole("region", region)).toBeNull();
  expect(calls.some((u) => u.searchParams.has("type"))).toBe(false);
});

it.each([
  { accounts: [], replaced: true },
  { accounts: [wallet], replaced: false },
])(
  "replaces the new-movement shortcut only without accounts",
  async ({ accounts, replaced }) => {
    await show({ accounts });
    await list();
    expect(!!document.querySelector("[data-first-steps]")).toBe(replaced);
  },
);
