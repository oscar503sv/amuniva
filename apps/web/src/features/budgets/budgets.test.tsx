import { webcrypto } from "node:crypto";
import { setTestFetch } from "../movement-form/test-request";
import { watchDashboardInvalidation } from "../dashboard-invalidation.test-support";
import type { ApiSchemas } from "@amuniva/api-client";
import { createMemoryHistory } from "@tanstack/react-router";
import { renderRoute } from "../../render-route.test-support";
import {
  act,
  cleanup,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { messages } from "../../lib/messages";
import { budgetKeys } from "../../lib/queries/budgets";
import { makeRouter } from "../../router";
import { budgetMessages } from "../../lib/catalogs/budgets";
import { periodDates } from "./period";

const spaceId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a0";
const id = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a1";
const food = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a2";
const travel = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a3";
const base = `/api/v1/spaces/${spaceId}`;
const budgets = base + "/budgets";
const detailPath = budgets + "/" + id;
const period = "2028-02";
const categories = [
  { id: food, kind: "EXPENSE", name: "Groceries", active: true },
  { id: travel, kind: "EXPENSE", name: "Travel", active: true },
  { id: "archived", kind: "EXPENSE", name: "Archived", active: false },
  { id: "salary", kind: "INCOME", name: "Salary", active: true },
];

function sample(): ApiSchemas["BudgetDetail"] {
  return {
    id,
    period,
    currency: "USD",
    totalLimit: "60.00",
    createdAt: "2028-02-01T00:00:00Z",
    updatedAt: "2028-02-01T00:00:00Z",
    totals: {
      spent: "68.25",
      allocated: "70.00",
      available: "-8.25",
      allocationsExceedTotal: true,
    },
    unbudgeted: { spent: "3.25" },
    allocations: [
      {
        categoryId: food,
        spent: "45.00",
        allocated: "45.00",
        available: "0.00",
        overspent: false,
      },
      {
        categoryId: travel,
        spent: "20.00",
        allocated: "25.00",
        available: "5.00",
        overspent: false,
      },
    ],
  };
}

function failure(
  status: number,
  code: string,
  fields: string[] = [],
  headers?: HeadersInit,
) {
  return Response.json(
    {
      error: {
        code,
        details: { fields },
        requestId: "test",
        message: "PRIVATE RAW ERROR",
      },
    },
    { status, headers },
  );
}

type Call = {
  method: string;
  path: string;
  query: Record<string, string>;
  body: unknown;
  key: string | null;
  version: string | null;
};

async function show(
  options: {
    budget?: ApiSchemas["BudgetDetail"];
    write?: (call: Call) => Response | undefined;
    read?: (call: Call) => Response | Promise<Response> | undefined;
    path?: string;
    locale?: "es" | "en";
  } = {},
) {
  let budget = options.budget;
  const calls: Call[] = [];
  setTestFetch(async (input, init) => {
    const request =
      input instanceof Request || typeof input !== "string"
        ? (input as Request)
        : new Request(input, init);
    const url = new URL(request.url);
    const call: Call = {
      method: request.method,
      path: url.pathname,
      query: Object.fromEntries(url.searchParams),
      body: request.body ? await request.json() : undefined,
      key: request.headers.get("Idempotency-Key"),
      version: request.headers.get("Budget-Version"),
    };
    calls.push(call);
    if (call.method === "GET") {
      const override = options.read?.(call);
      if (override) return override;
      switch (call.path) {
        case "/api/v1/auth/session":
          return Response.json({
            userId: spaceId,
            expiresAt: "2028-04-01T00:00:00Z",
          });
        case "/api/v1/me/profile":
          return Response.json({
            email: "test@example.test",
            displayName: null,
            preferredLocale: options.locale ?? "en",
            timeZone: "America/El_Salvador",
            remindersEnabled: true,
            emailVerified: true,
          });
        case "/api/v1/spaces":
          return Response.json([
            {
              id: "household",
              kind: "HOUSEHOLD",
              role: "MEMBER",
              currencyCode: "USD",
              name: "Home",
            },
            {
              id: spaceId,
              kind: "PERSONAL",
              role: "OWNER",
              currencyCode: "USD",
            },
          ]);
        case budgets:
          return Response.json({
            budgets:
              budget && call.query.from === budget.period ? [budget] : [],
          });
        case detailPath:
          if (budget) return Response.json(budget);
          return failure(404, "NOT_FOUND");
        case base + "/categories":
          return Response.json({ categories });
        case base + "/accounts":
          return Response.json({ accounts: [] });
        case base + "/transactions":
          return Response.json({ transactions: [], nextCursor: null });
        case base + "/reminders":
          return Response.json({ reminders: [], count: 0, nextCursor: null });
        case "/api/v1/household-invitations":
          return Response.json([]);
        case "/api/v1/me/shared-expense-inbox":
          return Response.json({ items: [], nextCursor: null });
      }
    }
    const override = options.write?.(call);
    if (override) return override;
    if (call.method === "POST" && call.path === budgets) {
      const body = call.body as ApiSchemas["CreateBudgetRequest"];
      budget = { ...sample(), period: body.period };
      if (!body.copyFromPrevious) {
        budget.totalLimit = null;
        budget.allocations = [];
        budget.totals = {
          ...budget.totals,
          allocated: "0.00",
          available: null,
          allocationsExceedTotal: false,
        };
      }
      return Response.json(budget, { status: 201 });
    }
    if (budget && call.path === detailPath && call.method === "PATCH") {
      budget.totalLimit = (
        call.body as ApiSchemas["UpdateBudgetRequest"]
      ).totalLimit;
      budget.totals.available = budget.totalLimit === null ? null : "31.75";
      budget.totals.allocationsExceedTotal = false;
    } else if (call.path === detailPath && call.method === "DELETE") {
      budget = undefined;
    } else if (budget && call.path.startsWith(detailPath + "/allocations/")) {
      const categoryId = call.path.split("/").at(-1)!;
      budget.allocations = budget.allocations.filter(
        (allocation) => allocation.categoryId !== categoryId,
      );
      if (call.method === "PUT") {
        const { amount } =
          call.body as ApiSchemas["PutBudgetAllocationRequest"];
        budget.allocations.push({
          categoryId,
          allocated: amount,
          spent: "0.00",
          available: amount,
          overspent: false,
        });
      }
    } else {
      throw new Error(`Unexpected request ${call.method} ${call.path}`);
    }
    return new Response(null, { status: 204 });
  });
  const router = makeRouter(
    "en",
    createMemoryHistory({ initialEntries: [options.path ?? "/app/budgets"] }),
  );
  await renderRoute(router);
  return { calls, router };
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  // Already March in UTC, still February in the profile zone.
  vi.setSystemTime(new Date("2028-03-01T02:00:00Z"));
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

afterEach(() => vi.useRealTimers());

it("loads the profile month, uses only the personal space, and stops at both inclusive bounds", async () => {
  const { calls } = await show();
  await screen.findByRole(
    "heading",
    { level: 1, name: "Budgets" },
    { timeout: 3000 },
  );
  expect(await screen.findByText("February 2028")).toBeVisible();
  expect(await screen.findByText("A plan for this month")).toBeVisible();
  expect(calls.find((call) => call.path === budgets)?.query).toEqual({
    from: period,
    to: period,
  });
  const previous = screen.getByRole("button", { name: "Previous month" });
  const next = screen.getByRole("button", { name: "Next month" });
  for (let index = 0; index < 60; index++) fireEvent.click(previous);
  expect(screen.getByText("February 2023")).toBeVisible();
  expect(previous).toBeDisabled();
  fireEvent.click(previous);
  for (let index = 0; index < 72; index++) fireEvent.click(next);
  expect(screen.getByText("February 2029")).toBeVisible();
  expect(next).toBeDisabled();
  fireEvent.click(next);
  await waitFor(() =>
    expect(calls.some((call) => call.query.from === "2029-02")).toBe(true),
  );
  expect(
    calls.some((call) =>
      ["2023-01", "2029-03"].includes(call.query.from ?? ""),
    ),
  ).toBe(false);
});

it.each([false, true])(
  "creates with copyFromPrevious=%s and refreshes the list and detail",
  async (copy) => {
    const { calls, router } = await show();
    fireEvent.click(
      await screen.findByRole("button", {
        name: copy ? "Copy from previous month" : "Create budget",
      }),
    );
    expect(await screen.findByText("Budget updated.")).toBeVisible();
    expect(
      await screen.findByRole("heading", { name: "Monthly spending" }),
    ).toBeVisible();
    const write = calls.find((call) => call.method === "POST");
    expect(write?.body).toEqual({ period, copyFromPrevious: copy });
    expect(write?.key).toMatch(/^[0-9a-f-]{36}$/);
    expect(
      calls.filter((call) => call.method === "GET" && call.path === budgets),
    ).toHaveLength(2);
    expect(
      router.options.context.queryClient.getQueryData(
        budgetKeys.detail(spaceId, "personal", id),
      ),
    ).toBeDefined();
    const month = screen.getByRole("heading", { name: "February 2028" });
    await waitFor(() => expect(month).toHaveFocus());
    if (!copy)
      expect(screen.getByRole("button", { name: "Set limit" })).toBeVisible();
  },
);

it("shows totals but keeps category actions loading until categories arrive", async () => {
  let resolveCategories!: (response: Response) => void;
  const pendingCategories = new Promise<Response>((resolve) => {
    resolveCategories = resolve;
  });
  const { router } = await show({
    budget: sample(),
    read: (call) =>
      call.path === base + "/categories" ? pendingCategories : undefined,
  });

  await waitFor(() =>
    expect(
      router.options.context.queryClient.getQueryData(
        budgetKeys.detail(spaceId, "personal", id),
      ),
    ).toBeDefined(),
  );
  expect(await screen.findByText("$68.25")).toBeVisible();
  expect(screen.getByText("Loading…")).toHaveAttribute("role", "status");
  expect(
    screen.queryByRole("heading", { name: "Category" }),
  ).not.toBeInTheDocument();
  expect(
    screen.queryByRole("button", { name: "Allocate to category" }),
  ).not.toBeInTheDocument();

  resolveCategories(Response.json({ categories }));
  expect(
    await screen.findByRole("heading", { name: "Groceries" }),
  ).toBeVisible();
});

it("drops malformed Activity URL filters before sending the request", async () => {
  const hostile = new URLSearchParams({
    categoryId: "<script>",
    from: "2028-13-99",
    to: "2028-02-30",
  });
  const { calls, router } = await show({ path: "/app/activity?" + hostile });

  expect(
    await screen.findByRole("heading", { name: "Activity" }),
  ).toBeVisible();
  expect(router.state.location.search).toEqual({
    categoryId: undefined,
    from: undefined,
    to: undefined,
  });
  await waitFor(() =>
    expect(
      calls.find((call) => call.path === base + "/transactions")?.query,
    ).toEqual({}),
  );
});

it("presents totals, near-limit and overspent bars, warnings, and a working Activity link", async () => {
  const budget = sample();
  budget.allocations[0] = {
    categoryId: food,
    spent: "45.00",
    allocated: "40.00",
    available: "-5.00",
    overspent: true,
  };
  budget.totals.allocated = "65.00";
  const { calls, router } = await show({ budget });
  expect(
    await screen.findByText(
      "Your allocations add up to more than the monthly limit.",
    ),
  ).toBeVisible();
  expect(screen.getByText("$3.25")).toBeVisible();
  expect(screen.getByText("-$8.25")).toBeVisible();
  const total = screen.getByRole("progressbar", { name: "Monthly spending" });
  expect(total).toHaveAttribute(
    "aria-valuetext",
    "$68.25 of $60.00. Over limit.",
  );
  expect(total).toHaveValue(100);
  expect(
    await screen.findByRole("progressbar", { name: "Groceries" }),
  ).toHaveAttribute("aria-valuetext", "$45.00 of $40.00. Over limit.");
  expect(screen.getByRole("progressbar", { name: "Travel" })).toHaveAttribute(
    "aria-valuetext",
    "$20.00 of $25.00. Near limit.",
  );
  fireEvent.click(
    screen.getByRole("link", { name: "View activity · Groceries" }),
  );
  expect(
    await screen.findByRole("heading", { name: "Activity" }),
  ).toBeVisible();
  const search = { categoryId: food, from: "2028-02-01", to: "2028-02-29" };
  expect(router.state.location.search).toEqual(search);
  await waitFor(() =>
    expect(
      calls.find((call) => call.path === base + "/transactions")?.query,
    ).toEqual(search),
  );
  await waitFor(() =>
    expect(screen.getByLabelText("Category")).toHaveValue(food),
  );
  expect(screen.getByLabelText("From")).toHaveValue(search.from);
  expect(screen.getByLabelText("To")).toHaveValue(search.to);
});

it("restricts new allocations, supports edits on archived categories, and confirms removal", async () => {
  const budget = sample();
  budget.allocations = [
    {
      categoryId: "archived",
      spent: "0.00",
      allocated: "25.00",
      available: "25.00",
      overspent: false,
    },
  ];
  const { calls } = await show({ budget });
  const assign = await screen.findByRole("button", {
    name: "Allocate to category",
  });
  await waitFor(() => expect(assign).toBeEnabled());
  assign.focus();
  fireEvent.click(assign);
  let dialog = within(
    screen.getByRole("dialog", { name: "Allocate to category" }),
  );
  expect(dialog.getByRole("heading")).toHaveFocus();
  expect(
    dialog.getAllByRole("option").map((option) => option.textContent),
  ).toEqual(["Choose a category", "Groceries", "Travel"]);
  expect(dialog.getByRole("button", { name: "Close" })).toHaveTextContent(/^$/);
  fireEvent.click(dialog.getByRole("button", { name: "Cancel" }));
  expect(assign).toHaveFocus();
  fireEvent.click(assign);
  dialog = within(screen.getByRole("dialog", { name: "Allocate to category" }));
  fireEvent.change(dialog.getByLabelText("Category"), {
    target: { value: food },
  });
  fireEvent.change(dialog.getByLabelText("Amount (USD)"), {
    target: { value: "12,34" },
  });
  fireEvent.click(dialog.getByRole("button", { name: "Save" }));
  expect(
    await screen.findByRole("heading", { name: "Groceries" }),
  ).toBeVisible();
  expect(calls.find((call) => call.method === "PUT")).toMatchObject({
    path: detailPath + "/allocations/" + food,
    body: { amount: "12.34" },
  });

  fireEvent.click(
    screen.getByRole("button", { name: "Edit allocation · Archived" }),
  );
  dialog = within(screen.getByRole("dialog", { name: "Edit allocation" }));
  expect(dialog.getByLabelText("Amount (USD)")).toHaveValue("25.00");
  fireEvent.change(dialog.getByLabelText("Amount (USD)"), {
    target: { value: "30" },
  });
  fireEvent.click(dialog.getByRole("button", { name: "Save" }));
  await waitFor(() =>
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
  );
  expect(screen.getByRole("progressbar", { name: "Archived" })).toHaveAttribute(
    "aria-valuetext",
    "$0.00 of $30.00. Within limit.",
  );

  fireEvent.click(
    screen.getByRole("button", { name: "Remove allocation · Groceries" }),
  );
  dialog = within(screen.getByRole("dialog", { name: "Remove allocation" }));
  expect(dialog.getByText("Groceries")).toBeVisible();
  expect(dialog.getByText(/Spending in this category will move/)).toBeVisible();
  expect(calls.some((call) => call.method === "DELETE")).toBe(false);
  fireEvent.click(dialog.getByRole("button", { name: "Remove allocation" }));
  await waitFor(() =>
    expect(
      screen.queryByRole("heading", { name: "Groceries" }),
    ).not.toBeInTheDocument(),
  );
  expect(
    calls.filter((call) => call.method === "GET" && call.path === detailPath),
  ).toHaveLength(4);
});

it("validates amounts, maps API field errors, edits and clears the limit, then deletes the budget", async () => {
  let rejected = false;
  const { calls, router } = await show({
    budget: sample(),
    write: (call) => {
      if (call.method === "PATCH" && !rejected) {
        rejected = true;
        return failure(400, "VALIDATION_FAILED", ["totalLimit"]);
      }
    },
  });
  const expectInvalidation = watchDashboardInvalidation(
    router.options.context.queryClient,
    spaceId,
  );
  fireEvent.click(await screen.findByRole("button", { name: "Edit limit" }));
  const dialog = within(screen.getByRole("dialog", { name: "Edit limit" }));
  const amount = dialog.getByLabelText("Amount (USD)");
  const save = dialog.getByRole("button", { name: "Save" });
  fireEvent.change(amount, { target: { value: "0" } });
  fireEvent.click(save);
  expect(amount).toHaveAttribute("aria-invalid", "true");
  expect(calls.some((call) => call.method === "PATCH")).toBe(false);
  fireEvent.change(amount, { target: { value: "100" } });
  fireEvent.click(save);
  await waitFor(() => expect(amount).toHaveAttribute("aria-invalid", "true"));
  expect(screen.queryByText("PRIVATE RAW ERROR")).not.toBeInTheDocument();
  fireEvent.click(save);
  await waitFor(() =>
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
  );
  expect(
    screen.getByRole("progressbar", { name: "Monthly spending" }),
  ).toHaveAttribute("aria-valuetext", "$68.25 of $100.00. Within limit.");
  await expectInvalidation();

  fireEvent.click(screen.getByRole("button", { name: "Edit limit" }));
  fireEvent.click(screen.getByRole("button", { name: "Remove limit" }));
  expect(
    await screen.findByRole("button", { name: "Set limit" }),
  ).toBeVisible();
  expect(
    screen.queryByRole("progressbar", { name: "Monthly spending" }),
  ).not.toBeInTheDocument();
  expect(
    calls.filter((call) => call.method === "PATCH").map((call) => call.body),
  ).toEqual([
    { totalLimit: "100.00" },
    { totalLimit: "100.00" },
    { totalLimit: null },
  ]);

  const remove = screen.getByRole("button", { name: "Delete budget" });
  expect(remove.closest(".budget-summary")).toBeInTheDocument();
  fireEvent.click(remove);
  expect(calls.some((call) => call.method === "DELETE")).toBe(false);
  const confirm = within(screen.getByRole("dialog", { name: "Delete budget" }));
  expect(
    confirm.getByText(/Your transactions and balances are kept/),
  ).toBeVisible();
  fireEvent.click(confirm.getByRole("button", { name: "Delete budget" }));
  expect(await screen.findByText("A plan for this month")).toBeVisible();
  expect(calls.find((call) => call.method === "DELETE")?.path).toBe(detailPath);
});

it("reuses a pending budget creation key after reload and rejects double clicks", async () => {
  vi.stubGlobal("crypto", webcrypto);
  const first = await show({ write: () => failure(503, "NOT_READY") });
  const create = await screen.findByRole("button", { name: "Create budget" });
  fireEvent.click(create);
  expect(create).toBeDisabled();
  fireEvent.click(create);
  await screen.findByText(/The service is having a temporary problem/);
  const writes = first.calls.filter((call) => call.method === "POST");
  expect(writes).toHaveLength(1);
  expect(writes[0]!.key).toBeTruthy();
  cleanup();
  const second = await show();
  fireEvent.click(await screen.findByRole("button", { name: "Create budget" }));
  await screen.findByText("Budget updated.");
  expect(second.calls.find((call) => call.method === "POST")?.key).toBe(
    writes[0]!.key,
  );
});

it("keeps a creation key across retries, waits on 429, and replaces rejected keys", async () => {
  let attempt = 0;
  const { calls } = await show({
    write: () => {
      attempt++;
      if (attempt === 1)
        return failure(429, "RATE_LIMITED", [], { "Retry-After": "1" });
      if (attempt === 2) return failure(409, "IDEMPOTENCY_KEY_REUSED");
    },
  });
  const create = await screen.findByRole("button", { name: "Create budget" });
  fireEvent.click(create);
  const status = await screen.findByRole("group", {
    name: /Too many attempts/,
  });
  await waitFor(() => expect(status).toHaveFocus());
  expect(create).toBeDisabled();
  act(() => vi.setSystemTime(new Date("2028-03-01T02:00:01Z")));
  await waitFor(() => expect(create).toBeEnabled(), { timeout: 2500 });
  fireEvent.click(create);
  expect(
    await screen.findByText(
      "The budget creation request conflicted. Try again.",
    ),
  ).toBeVisible();
  fireEvent.click(create);
  expect(await screen.findByText("Budget updated.")).toBeVisible();
  const keys = calls
    .filter((call) => call.method === "POST")
    .map((call) => call.key);
  expect(keys[0]).toBe(keys[1]);
  expect(keys[0]).not.toBe(keys[2]);
});

it.each([
  [404, "NOT_FOUND", "This budget or category is no longer available."],
  [409, "BUDGET_PERIOD_EXISTS", "A budget already exists for this month."],
] as const)("localizes creation failure %s", async (status, code, message) => {
  await show({ write: () => failure(status, code) });
  fireEvent.click(await screen.findByRole("button", { name: "Create budget" }));
  expect(await screen.findByText(message)).toBeVisible();
  expect(screen.queryByText("PRIVATE RAW ERROR")).not.toBeInTheDocument();
});

it("drops a stale detail after the month is refreshed", async () => {
  let stale = true;
  await show({
    budget: sample(),
    read: (call) => {
      if (call.path === detailPath) {
        stale = false;
        return failure(404, "NOT_FOUND");
      }
      if (call.path === budgets && !stale)
        return Response.json({ budgets: [] });
    },
  });
  expect(
    await screen.findByText("This budget or category is no longer available."),
  ).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Try again" }));
  expect(await screen.findByText("A plan for this month")).toBeVisible();
});

it("uses the existing session handler when a budget read returns 401", async () => {
  const { router } = await show({
    read: (call) =>
      call.path === budgets ? failure(401, "UNAUTHENTICATED") : undefined,
  });
  await waitFor(() => expect(router.state.location.pathname).toBe("/login"));
  await waitFor(() =>
    expect(
      router.options.context.queryClient
        .getQueryCache()
        .findAll({ queryKey: budgetKeys.all(spaceId, "personal") }),
    ).toHaveLength(0),
  );
});

it("shows the current budget on the overview", async () => {
  await show({ budget: sample(), path: "/app" });
  expect(
    await screen.findByRole("link", { name: "View budget" }),
  ).toHaveAttribute("href", "/app/budgets");
  expect(await screen.findByText("$68.25")).toBeVisible();
  expect(screen.getByText("Budget available")).toBeVisible();
  expect(screen.getByText(/limit minus this month’s spending/)).toBeVisible();
  expect(
    screen.getByRole("progressbar", { name: "Monthly spending" }),
  ).toHaveAttribute("value", "100");
});

it.each([
  ["68.25", "-8.25", "Over limit"],
  ["60.00", "0.00", "At limit"],
  ["48.00", "12.00", "Near limit"],
  ["35.10", "24.90", "Within limit"],
] as const)(
  "keeps the budget status accessible while masking %s on the overview",
  async (spent, available, status) => {
    const budget = sample();
    budget.totals = { ...budget.totals, spent, available };
    await show({ budget, path: "/app" });
    const progress = await screen.findByRole("progressbar", {
      name: "Monthly spending",
    });
    const card = progress.closest("section")!;
    fireEvent.click(screen.getByRole("button", { name: "Hide amounts" }));
    const label = within(card).getByText(status);
    expect(label).toBeVisible();
    expect(label.closest('[aria-hidden="true"]')).toBeNull();
    expect(label.querySelector("svg")).toHaveAttribute("aria-hidden", "true");
    expect(within(card).getAllByText("Amount hidden")).toHaveLength(2);
    expect(
      card.querySelector(
        "progress, [aria-valuetext], [aria-valuenow], [stroke-dasharray]",
      ),
    ).toBeNull();
    for (const amount of [spent, available, "60.00"])
      expect(card.innerHTML).not.toContain(amount);
    expect(card.innerHTML).not.toMatch(/\d\s*%/);
    fireEvent.click(screen.getByRole("button", { name: "Show amounts" }));
    expect(within(card).getByRole("progressbar")).toHaveAttribute(
      "aria-valuetext",
      `$${spent} of $60.00. ${status}.`,
    );
  },
);

it("uses the overview's own empty-budget text after dismissing first steps", async () => {
  await show({ path: "/app" });
  fireEvent.click(
    await screen.findByRole("button", { name: "Hide first steps" }),
  );
  expect(
    await screen.findByText("You don't have a budget for this month yet."),
  ).toBeVisible();
});

it("renders Spanish and keeps both sets of budget translations", async () => {
  await show({ locale: "es" });
  expect(
    await screen.findByRole("button", { name: "Copiar del mes anterior" }),
  ).toBeVisible();
  expect(Object.keys(budgetMessages.es).sort()).toEqual(
    Object.keys(budgetMessages.en).sort(),
  );
  for (const [key, value] of Object.entries(budgetMessages.es)) {
    expect(messages.es[key as keyof typeof budgetMessages.es]).toBe(value);
    expect(messages.en[key as keyof typeof budgetMessages.en]).toBe(
      budgetMessages.en[key as keyof typeof budgetMessages.en],
    );
  }
  expect(periodDates("2100-02")).toEqual({
    from: "2100-02-01",
    to: "2100-02-28",
  });
});

it("removes amounts, progress values and ring geometry in private mode", async () => {
  await show({ budget: sample() });
  await screen.findByRole("progressbar", { name: "Monthly spending" });
  await screen.findByRole("progressbar", { name: "Groceries" });
  expect(document.querySelector("[stroke-dasharray]")).toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: "Hide amounts" }));
  expect(screen.queryByRole("progressbar")).not.toBeInTheDocument();
  expect(document.querySelector("[stroke-dasharray]")).toBeNull();
  expect(document.body.innerHTML).not.toMatch(
    /68\.25|60\.00|70\.00|3\.25|45\.00|8\.25/,
  );
  expect(screen.queryByText(">100%")).not.toBeInTheDocument();
  expect(screen.getByText("Over limit")).toBeVisible();
  expect(screen.getByText("At limit")).toBeVisible();
  expect(screen.getByText("Near limit")).toBeVisible();
  for (const name of ["Edit limit", "Edit allocation · Groceries"]) {
    fireEvent.click(screen.getByRole("button", { name }));
    const dialog = within(screen.getByRole("dialog"));
    expect(dialog.getByLabelText("Amount (USD)")).toHaveValue("");
    expect(dialog.getByText(/replace the hidden amount/)).toBeVisible();
    fireEvent.click(dialog.getByRole("button", { name: "Cancel" }));
  }
});

it("returns directly to the profile month with keyboard focus on its heading", async () => {
  await show({ budget: sample() });
  await screen.findByRole("heading", { name: "Groceries" });
  fireEvent.click(screen.getByRole("button", { name: "Previous month" }));
  expect(
    await screen.findByText("This month has ended and had no budget"),
  ).toBeVisible();
  expect(screen.queryByText("$68.25")).not.toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: "Current month" }));
  expect(screen.getByRole("heading", { name: "February 2028" })).toHaveFocus();
  expect(await screen.findByText("$68.25")).toBeVisible();
});

it("explains a past month without a budget and still allows creating one", async () => {
  const { calls } = await show();
  await screen.findByText("A plan for this month");
  expect(
    screen.queryByRole("button", { name: "Go to current month" }),
  ).not.toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: "Next month" }));
  expect(await screen.findByText("A plan for this month")).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Current month" }));
  fireEvent.click(screen.getByRole("button", { name: "Previous month" }));
  expect(
    await screen.findByText("This month has ended and had no budget"),
  ).toBeVisible();
  expect(screen.queryByText("A plan for this month")).not.toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: "Go to current month" }));
  expect(screen.getByRole("heading", { name: "February 2028" })).toHaveFocus();
  expect(await screen.findByText("A plan for this month")).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Previous month" }));
  await screen.findByText("This month has ended and had no budget");
  fireEvent.click(screen.getByRole("button", { name: "Create budget" }));
  await waitFor(() =>
    expect(calls.find((call) => call.method === "POST")?.body).toEqual({
      period: "2028-01",
      copyFromPrevious: false,
    }),
  );
});

it("prioritizes over, at and near the limit, keeping the API order for ties", async () => {
  const budget = sample();
  budget.allocations.unshift({
    categoryId: "normal",
    spent: "79.99",
    allocated: "100.00",
    available: "20.01",
    overspent: false,
  });
  budget.allocations.push(
    {
      categoryId: "archived",
      spent: "100.01",
      allocated: "100.00",
      available: "-0.01",
      overspent: true,
    },
    {
      categoryId: "near",
      spent: "80.00",
      allocated: "100.00",
      available: "20.00",
      overspent: false,
    },
  );
  await show({
    budget,
    read: (call) =>
      call.path === base + "/categories"
        ? Response.json({
            categories: [
              ...categories,
              { id: "normal", kind: "EXPENSE", name: "Rent", active: true },
              { id: "near", kind: "EXPENSE", name: "Water", active: true },
            ],
          })
        : undefined,
  });
  const list = within(await screen.findByRole("list", { name: "By category" }));
  expect(list.getAllByRole("heading").map((item) => item.textContent)).toEqual([
    "Archived",
    "Groceries",
    "Travel",
    "Water",
    "Rent",
  ]);
  expect(list.getByRole("progressbar", { name: "Groceries" })).toHaveAttribute(
    "aria-valuetext",
    "$45.00 of $45.00. At limit.",
  );
  expect(list.getByText("Over limit")).toBeVisible();
  expect(list.getByText("At limit")).toBeVisible();
  expect(list.getAllByText("Near limit")).toHaveLength(2);
  expect(list.getByText("Within limit")).toBeVisible();
});

it("shows unbudgeted net refunds even without a monthly limit or allocations", async () => {
  const budget = sample();
  budget.totalLimit = null;
  budget.totals = {
    spent: "-4.12",
    allocated: "0.00",
    available: null,
    allocationsExceedTotal: false,
  };
  budget.unbudgeted.spent = "-4.12";
  budget.allocations = [];
  await show({ budget });
  expect(
    await screen.findByText("There are no allocations for this month yet."),
  ).toBeVisible();
  expect(screen.getAllByText("-$4.12")).toHaveLength(2);
  expect(
    screen.getByText(/Already included in monthly spending/),
  ).toBeVisible();
  expect(screen.getByRole("button", { name: "Set limit" })).toBeEnabled();
  expect(screen.queryByRole("progressbar")).not.toBeInTheDocument();
  expect(screen.queryByText("Available")).not.toBeInTheDocument();
});

it.each([
  ["0.01", "99.99", 0, "<1%"],
  ["79.99", "20.01", 79, "79%"],
  ["80.00", "20.00", 80, "80%"],
  ["100.00", "0.00", 100, "100%"],
  ["100.01", "-0.01", 100, ">100%"],
] as const)(
  "represents %s of a hundred without rounding across a threshold",
  async (spent, available, percent, text) => {
    const budget = sample();
    budget.totalLimit = "100.00";
    budget.totals = {
      spent,
      allocated: "0.00",
      available,
      allocationsExceedTotal: false,
    };
    budget.allocations = [];
    budget.unbudgeted.spent = spent;
    await show({ budget });
    const progress = await screen.findByRole("progressbar", {
      name: "Monthly spending",
    });
    expect(progress).toHaveValue(percent);
    expect(screen.getByText(text)).toBeVisible();
    expect(
      screen.getByText(text).closest('[aria-hidden="true"]'),
    ).not.toBeNull();
  },
);

it("keeps negative net spending and availability above the cap in the accessible summary", async () => {
  const budget = sample();
  budget.totals = {
    spent: "-3.50",
    allocated: "0.00",
    available: "63.50",
    allocationsExceedTotal: false,
  };
  budget.allocations = [];
  budget.unbudgeted.spent = "-3.50";
  await show({ budget, locale: "es" });
  const progress = await screen.findByRole("progressbar", {
    name: "Gasto del mes",
  });
  expect(progress).toHaveValue(0);
  expect(progress).toHaveAttribute(
    "aria-valuetext",
    "-$3.50 de $60.00. Dentro del límite.",
  );
  expect(screen.getByText("$63.50")).toBeVisible();
  expect(screen.queryByText("0%")).not.toBeInTheDocument();
});

it("recovers the month without leaking a read error or rendering an empty budget", async () => {
  let failed = false;
  await show({
    budget: sample(),
    read: (call) => {
      if (call.path === budgets && !failed) {
        failed = true;
        return failure(503, "NOT_READY");
      }
    },
  });
  const retry = await screen.findByRole("button", { name: "Try again" });
  expect(screen.queryByText("PRIVATE RAW ERROR")).not.toBeInTheDocument();
  expect(
    screen.queryByRole("button", { name: "Create budget" }),
  ).not.toBeInTheDocument();
  fireEvent.click(retry);
  expect(await screen.findByText("$68.25")).toBeVisible();
});

const homePath = "/api/v1/spaces/household/household-budgets";
const homeRoute = "/app/household/budgets";
function householdSample(): ApiSchemas["HouseholdBudgetDetail"] {
  const contributions = [
    {
      former: false,
      memberKey: "a".repeat(64),
      displayName: "Taylor",
      paid: "32.27",
    },
    { former: true, paid: "12.73" },
  ];
  const budget = sample();
  return {
    ...budget,
    version: "revision-one",
    contributions,
    uncategorized: [],
    categories: [{ id: food, code: "FOOD", spent: "45.00", contributions }],
    expenses: [
      { id: travel, date: "2028-02-24", amount: "32.27", categoryId: food },
      { id: spaceId, date: "2028-02-25", amount: "12.73", categoryId: food },
    ],
    allocations: budget.allocations.slice(0, 1),
    unbudgeted: { spent: "0.00" },
    totals: {
      spent: "45.00",
      available: "15.00",
      allocated: "45.00",
      allocationsExceedTotal: false,
    },
  };
}
function homeRead(budget: ApiSchemas["HouseholdBudgetDetail"], call: Call) {
  if (call.path === homePath) return Response.json({ budgets: [budget] });
  if (call.path === homePath + "/" + id) return Response.json(budget);
}

it("uses household payments, masks all amounts and classifies without personal categories", async () => {
  const budget = householdSample();
  const { calls } = await show({
    path: homeRoute,
    read: (call) => homeRead(budget, call),
    write: (call) => {
      if (call.method === "PUT") return new Response(null, { status: 204 });
    },
  });
  expect(
    await screen.findByRole("heading", { name: "Paid by member" }),
  ).toBeVisible();
  expect(screen.getAllByText("Taylor")).toHaveLength(2);
  expect(screen.getAllByText("Former member")).toHaveLength(2);
  expect(screen.getByRole("heading", { name: "Food" })).toBeVisible();
  expect(screen.queryByRole("link", { name: /View activity/ })).toBeNull();
  expect(
    calls.some(
      (call) => call.path.endsWith("/categories") || call.path === budgets,
    ),
  ).toBe(false);
  fireEvent.click(screen.getByText("Categorize shared expenses"));
  fireEvent.click(screen.getByRole("button", { name: "Hide amounts" }));
  expect(document.body.innerHTML).not.toMatch(/32\.27|12\.73|45\.00|60\.00/);
  fireEvent.change(
    screen.getByRole("combobox", {
      name: /Choose a category.*Shared expense 1/,
    }),
    { target: { value: "" } },
  );
  expect(await screen.findByText("Budget updated.")).toBeVisible();
  expect(calls.find((call) => call.method === "PUT")).toMatchObject({
    path: homePath + "/" + id + "/expenses/" + travel,
    body: { categoryId: null },
    version: "revision-one",
  });
});

it("keeps each payer row when names match, payments change and the order changes", async () => {
  const budget = householdSample();
  const first = {
    former: false,
    memberKey: "a".repeat(64),
    displayName: "Taylor",
    paid: "32.27",
  };
  const second = {
    former: false,
    memberKey: "b".repeat(64),
    displayName: "Taylor",
    paid: "12.73",
  };
  budget.contributions = [first, second];
  const { router } = await show({
    path: homeRoute,
    read: (call) => homeRead(budget, call),
  });
  await screen.findByRole("heading", { name: "Paid by member" });
  const totalList = screen.getAllByLabelText("Paid by member")[0]!;
  const firstRow = within(totalList).getByText("$32.27").parentElement;
  budget.contributions = [
    { ...second, paid: "14.73" },
    { ...first, paid: "30.27" },
  ];
  await act(async () => {
    await router.options.context.queryClient.invalidateQueries({
      queryKey: budgetKeys.detail("household", "household", id),
    });
  });
  expect((await within(totalList).findByText("$30.27")).parentElement).toBe(
    firstRow,
  );
});

it("keeps the revision from dialog open and reloads a conflict without overwriting", async () => {
  const budget = householdSample();
  const { calls, router } = await show({
    path: homeRoute,
    read: (call) => homeRead(budget, call),
    write: (call) => {
      if (call.method === "PATCH") {
        budget.version = "revision-three";
        budget.totalLimit = "171.00";
        return failure(409, "BUDGET_VERSION_CONFLICT");
      }
    },
  });
  fireEvent.click(await screen.findByRole("button", { name: "Edit limit" }));
  const dialog = within(screen.getByRole("dialog"));
  fireEvent.change(dialog.getByLabelText("Amount (USD)"), {
    target: { value: "75" },
  });
  budget.version = "revision-two";
  budget.totalLimit = "158.00";
  await act(async () => {
    await router.options.context.queryClient.invalidateQueries({
      queryKey: budgetKeys.all("household", "household"),
    });
  });
  await screen.findByText("$158.00");
  fireEvent.click(dialog.getByRole("button", { name: "Save" }));
  expect(await screen.findByText(messages.en.budgetConflict)).toBeVisible();
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(await screen.findByText("$171.00")).toBeVisible();
  expect(
    calls.filter((call) => call.method === "PATCH").map((call) => call.version),
  ).toEqual(["revision-one"]);
});

it("copies an empty household month in Spanish and preserves the key on retry", async () => {
  vi.stubGlobal("crypto", webcrypto);
  let created = false;
  const budget = householdSample();
  const { calls } = await show({
    path: homeRoute,
    locale: "es",
    read: (call) =>
      !created && call.path === homePath
        ? Response.json({ budgets: [] })
        : homeRead(budget, call),
    write: (call) => {
      if (call.method !== "POST") return;
      if (!created) {
        created = true;
        return failure(503, "INTERNAL_ERROR");
      }
      return Response.json(budget, { status: 201 });
    },
  });
  const copy = await screen.findByRole("button", {
    name: messages.es.budgetCopy,
  });
  fireEvent.click(copy);
  await screen.findByText(messages.es.requestServerError);
  fireEvent.click(copy);
  expect(await screen.findByText(messages.es.budgetPaidBy)).toBeVisible();
  const posts = calls.filter((call) => call.method === "POST");
  expect(posts).toHaveLength(2);
  expect(posts[0]).toMatchObject({
    path: homePath,
    body: { period, copyFromPrevious: true },
  });
  expect(posts[0]?.key).toBeTruthy();
  expect(posts[1]?.key).toBe(posts[0]?.key);
});

it("disables month deletion while a write is rate limited", async () => {
  await show({
    budget: sample(),
    write: () => failure(429, "RATE_LIMITED", [], { "Retry-After": "30" }),
  });
  const remove = await screen.findByRole("button", { name: "Delete budget" });
  expect(remove).toBeEnabled();
  fireEvent.click(screen.getByRole("button", { name: "Edit limit" }));
  fireEvent.click(screen.getByRole("button", { name: "Remove limit" }));
  await screen.findByRole("group", { name: /Too many attempts/ });
  expect(remove).toBeDisabled();
});

const eventBase = base + "/event-budgets";
const trip: ApiSchemas["EventBudget"] = {
  id,
  version: travel,
  status: "ACTIVE",
  name: "Trip",
  startDate: "2028-04-01",
  endDate: "2028-04-10",
  currency: "USD",
  target: "20.00",
  spent: "23.25",
  available: "-3.25",
};

it("keeps the personal events view in the URL and separates archived plans", async () => {
  const { router, calls } = await show({
    read: ({ path, query }) =>
      path === eventBase
        ? Response.json({
            budgets:
              query.status === "ACTIVE"
                ? [trip]
                : [{ ...trip, id: food, status: "ARCHIVED", name: "Past" }],
          })
        : undefined,
  });
  fireEvent.click(
    await screen.findByRole("link", { name: "Events and projects" }),
  );
  expect(await screen.findByRole("link", { name: "Trip" })).toBeVisible();
  expect(await screen.findByRole("link", { name: "Past" })).toBeVisible();
  expect(router.state.location.search).toEqual({ events: "all" });
  expect(screen.getByRole("progressbar", { name: "Trip" })).toHaveValue(100);
  expect(
    calls
      .filter((c) => c.path === eventBase)
      .map((c) => c.query.status)
      .sort(),
  ).toEqual(["ACTIVE", "ARCHIVED"]);
  fireEvent.click(screen.getByRole("link", { name: "Monthly" }));
  await waitFor(() =>
    expect(router.state.location.search.events).toBeUndefined(),
  );
});

it("drops the stale detail when the event was deleted elsewhere", async () => {
  const path = eventBase + "/" + id;
  let deleted = false;
  await show({
    path: "/app/budgets?events=" + id,
    read: (c) => {
      if (deleted && c.path.startsWith(path)) return failure(404, "NOT_FOUND");
      if (c.path === path) return Response.json(trip);
      if (c.path === path + "/movements")
        return Response.json({ movements: [], nextCursor: null });
    },
    write: () => {
      deleted = true;
      return failure(404, "NOT_FOUND");
    },
  });
  fireEvent.click(await screen.findByRole("button", { name: "Archive" }));
  expect(
    await screen.findByText(budgetMessages.en.budgetMissing),
  ).toBeVisible();
  expect(screen.queryByText("Trip")).toBeNull();
  expect(screen.queryByRole("button", { name: "Edit budget" })).toBeNull();
  expect(screen.queryByRole("button", { name: "Delete budget" })).toBeNull();
});

it("requires confirmation and preserves the opening version on a conflicting deletion", async () => {
  const path = eventBase + "/" + id;
  let event = trip;
  const { calls } = await show({
    path: "/app/budgets?events=" + id,
    read: (c) => {
      if (c.path === path) return Response.json(event);
      if (c.path === path + "/movements")
        return Response.json({ movements: [], nextCursor: null });
    },
    write: (c) => {
      if (c.method === "DELETE") {
        event = { ...trip, version: food, name: "Updated" };
        return failure(409, "BUDGET_VERSION_CONFLICT");
      }
    },
  });
  fireEvent.click(await screen.findByRole("button", { name: "Delete budget" }));
  const dialog = within(await screen.findByRole("dialog"));
  expect(calls.some((c) => c.method === "DELETE")).toBe(false);
  fireEvent.click(dialog.getByRole("button", { name: "Delete budget" }));
  expect(await dialog.findByText(/The budget changed/)).toBeVisible();
  expect(calls.find((c) => c.method === "DELETE")?.version).toBe(travel);
  expect(dialog.getByRole("button", { name: "Delete budget" })).toBeDisabled();
  expect(await screen.findByText("Updated")).toBeInTheDocument();
});

it("reuses the canonical event creation key after a transient failure and explains the Free limit", async () => {
  vi.stubGlobal("crypto", webcrypto);
  let count = 0;
  const { calls } = await show({
    path: "/app/budgets?events=all",
    read: (c) =>
      c.path === eventBase ? Response.json({ budgets: [] }) : undefined,
    write: (c) =>
      c.path === eventBase
        ? ++count === 1
          ? failure(503, "TRANSIENT_CONFLICT")
          : failure(409, "PLAN_LIMIT_REACHED")
        : undefined,
  });
  fireEvent.click(await screen.findByRole("button", { name: "Create budget" }));
  const dialog = within(await screen.findByRole("dialog"));
  for (const [label, value] of [
    ["Name", " Trip "],
    ["Planned amount (USD)", "20"],
    ["Start date", trip.startDate],
    ["End date", trip.endDate],
  ] as const)
    fireEvent.change(dialog.getByLabelText(label), { target: { value } });
  const create = dialog.getByRole("button", { name: "Create budget" });
  fireEvent.click(create);
  await waitFor(() => expect(count).toBe(1));
  await waitFor(() => expect(create).not.toHaveAttribute("aria-busy", "true"));
  fireEvent.click(create);
  await dialog.findByText(/Archive an active event/);
  const writes = calls.filter((c) => c.method === "POST");
  expect(writes[0]?.body).toEqual({
    name: "Trip",
    target: "20.00",
    startDate: trip.startDate,
    endDate: trip.endDate,
  });
  expect(writes[0]?.key).toBeTruthy();
  expect(writes[1]?.key).toBe(writes[0]?.key);
});

it("shows only eligible costs, moves a loan payment and hides event amounts accessibly", async () => {
  const path = eventBase + "/" + id;
  const expense = {
    id: food,
    type: "EXPENSE",
    effectiveDate: "2027-12-10",
    description: "Deposit",
    currency: "USD",
    amount: "100.00",
  };
  const loan = {
    ...expense,
    id: travel,
    type: "LOAN_PAYMENT",
    description: "Loan",
    eventBudgetId: food,
    loanPayment: { interest: "1.10", fees: "0.15" },
  };
  const { calls } = await show({
    path: "/app/budgets?events=" + id,
    read: (c) => {
      if (c.path === path) return Response.json(trip);
      if (c.path === path + "/movements")
        return Response.json({ movements: [], nextCursor: null });
      if (c.path === base + "/transactions")
        return Response.json({
          transactions: [
            expense,
            loan,
            { ...expense, id: "reversed", reversedBy: travel },
            { ...expense, id: "assigned", eventBudgetId: id },
            { ...expense, id: "shared", sharedExpense: {} },
            {
              ...loan,
              id: "principal",
              loanPayment: { interest: "0.00", fees: "0.00" },
            },
          ],
          nextCursor: null,
        });
    },
    write: (c) =>
      c.method === "PUT" ? new Response(null, { status: 204 }) : undefined,
  });
  const add = await screen.findByRole("button", { name: "Add expenses" });
  fireEvent.click(screen.getByRole("button", { name: "Hide amounts" }));
  expect(screen.queryByRole("progressbar")).toBeNull();
  expect(screen.getAllByText("Amount hidden").length).toBeGreaterThanOrEqual(3);
  expect(screen.queryByText(/23\.25/)).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Show amounts" }));
  fireEvent.click(add);
  const dialog = within(await screen.findByRole("dialog"));
  const move = await dialog.findByRole("button", {
    name: "Move to this event",
  });
  expect(dialog.getAllByRole("listitem")).toHaveLength(2);
  expect(move).toHaveAccessibleDescription(/Loan.*1\.25/);
  expect(
    dialog.getByRole("button", { name: "Assign" }),
  ).toHaveAccessibleDescription(/Deposit/);
  fireEvent.click(move);
  await dialog.findByText("Assignment updated.");
  expect(calls.find((c) => c.method === "PUT")?.path).toBe(
    path + "/movements/" + travel,
  );
});

it.each([true, false])(
  "moves focus after changing event links and uses the row currency (assign=%s)",
  async (assign) => {
    const path = eventBase + "/" + id;
    const costs = [food, travel].map((key) => ({
      id: key,
      description: key === food ? "Deposit" : "Lunch",
      amount: "123",
      contribution: "123",
      currency: "JPY",
      type: "EXPENSE",
      effectiveDate: "2028-04-03",
    }));
    await show({
      path: "/app/budgets?events=" + id,
      read: (c) => {
        if (c.path === path)
          return Response.json({
            ...trip,
            currency: "JPY",
            target: "300",
            spent: "246",
            available: "54",
          });
        if (c.path === path + "/movements")
          return Response.json({
            movements: assign ? [] : costs,
            nextCursor: null,
          });
        if (c.path === base + "/transactions")
          return Response.json({ transactions: costs, nextCursor: null });
      },
      write: (c) => {
        if (c.method !== (assign ? "PUT" : "DELETE")) return;
        const index = costs.findIndex((cost) => c.path.endsWith("/" + cost.id));
        if (index < 0) return;
        costs.splice(index, 1);
        return new Response(null, { status: 204 });
      },
    });
    if (assign)
      fireEvent.click(
        await screen.findByRole("button", { name: "Add expenses" }),
      );
    const container = assign
      ? within(await screen.findByRole("dialog"))
      : screen;
    const [first, next] = await container.findAllByRole("button", {
      name: assign ? "Assign" : "Remove",
    });
    expect(first).toHaveAccessibleDescription(/Deposit.*¥123/);
    first!.focus();
    fireEvent.click(first!);
    await waitFor(() => expect(next).toHaveFocus());
    fireEvent.click(next!);
    await waitFor(() =>
      expect(
        container.getByRole("heading", {
          name: assign ? "Recent expenses" : "Assigned expenses",
        }),
      ).toHaveFocus(),
    );
  },
);

it("keeps event navigation, plan usage and expense candidates in the household", async () => {
  const root = "/api/v1/spaces/household";
  const events = root + "/event-budgets";
  const path = events + "/" + id;
  const item = { ...trip, endDate: trip.startDate };
  const expense = {
    id: food,
    description: "Dinner",
    type: "EXPENSE",
    effectiveDate: "2028-03-28",
    sharedStatus: "PENDING_PAYER",
    payer: { former: false, displayName: "Taylor" },
    contribution: "0.00",
    reversed: false,
  };
  let assigned = false;
  const { router, calls } = await show({
    path: homeRoute + "?events=all",
    read: (c) => {
      if (c.path === root + "/plan")
        return Response.json({
          name: "FREE",
          version: 1,
          enforced: true,
          usage: [
            { resource: "members", used: 2, limit: 2 },
            { resource: "eventBudgets", used: 1, limit: 1 },
          ],
        });
      if (c.path === events)
        return Response.json({
          budgets: c.query.status === "ACTIVE" ? [item] : [],
        });
      if (c.path === path) return Response.json(item);
      if (c.path === path + "/movements")
        return Response.json({
          movements:
            assigned !== (c.query.candidates === "true") ? [expense] : [],
          nextCursor: null,
        });
    },
    write: (c) => {
      if (c.path === path + "/movements/" + food && c.method === "PUT") {
        assigned = true;
        return new Response(null, { status: 204 });
      }
    },
  });
  expect(await screen.findByText("Active events and projects")).toBeVisible();
  expect(screen.queryByText("Members")).toBeNull();
  fireEvent.click(await screen.findByRole("link", { name: "Trip" }));
  const add = await screen.findByRole("button", { name: "Add expenses" });
  expect(router.state.location.pathname).toBe(homeRoute);
  expect(document.querySelectorAll(".event-summary time")).toHaveLength(1);
  fireEvent.click(add);
  const dialog = within(await screen.findByRole("dialog"));
  const assign = await dialog.findByRole("button", { name: "Assign" });
  expect(dialog.getByText(/Paid by Taylor/)).toHaveTextContent(
    "Waiting for payer",
  );
  fireEvent.click(assign);
  await waitFor(() => expect(dialog.getByRole("heading")).toHaveFocus());
  fireEvent.click(dialog.getByRole("button", { name: "Close" }));
  expect(await screen.findByRole("button", { name: "Remove" })).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Hide amounts" }));
  expect(screen.queryByText("Dinner")).toBeNull();
  expect(document.body).not.toHaveTextContent(/23\.25|0\.00/);
  expect(
    calls.some((c) => c.path === eventBase || c.path.endsWith("/transactions")),
  ).toBe(false);
  fireEvent.click(
    screen.getByRole("link", {
      name: messages.en.backHouseholdEvents,
    }),
  );
  await waitFor(() => expect(router.state.location.search.events).toBe("all"));
  expect(router.state.location.pathname).toBe(homeRoute);
});
