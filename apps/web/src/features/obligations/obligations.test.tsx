import { setTestFetch } from "../movement-form/test-request";
import { watchDashboardInvalidation } from "../dashboard-invalidation.test-support";
import type { ApiSchemas } from "@amuniva/api-client";
import { createMemoryHistory, RouterProvider } from "@tanstack/react-router";
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { messages } from "../../lib/messages";
import { makeRouter } from "../../router";
import { addDays } from "../../lib/obligation-dates";
import { obligationMessages } from "../../lib/catalogs/obligations";

const spaceId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a0";
const wallet = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a1";
const card = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a2";
const food = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a3";
const rentId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6b1";
const internetId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6b2";
const mobileId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6b4";
const gymId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6b3";
const occOverdue = "0193d88a-9e4b-7ade-9856-a9c7ba23e6c1";
const occToday = "0193d88a-9e4b-7ade-9856-a9c7ba23e6c2";
const occWeek = "0193d88a-9e4b-7ade-9856-a9c7ba23e6c3";
const occMonth = "0193d88a-9e4b-7ade-9856-a9c7ba23e6c4";
const occLater = "0193d88a-9e4b-7ade-9856-a9c7ba23e6c5";
const linkedMovementId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6e7";
const occPaid = "0193d88a-9e4b-7ade-9856-a9c7ba23e6c6";
const occSkipped = "0193d88a-9e4b-7ade-9856-a9c7ba23e6c7";
const coCard = "0193d88a-9e4b-7ade-9856-a9c7ba23e6d8";
const coCard2 = "0193d88a-9e4b-7ade-9856-a9c7ba23e6d9";
const occCardDue = "0193d88a-9e4b-7ade-9856-a9c7ba23e6ca";
const occCardPlans = "0193d88a-9e4b-7ade-9856-a9c7ba23e6cb";
const base = `/api/v1/spaces/${spaceId}`;
const summaryPath = base + "/obligation-occurrences/summary";
const today = "2026-12-17";
const defaultFrom = addDays(today, -275);
const defaultTo = addDays(today, 90);

const account: ApiSchemas["Account"] = {
  id: wallet,
  name: "Wallet",
  type: "CASH",
  class: "ASSET",
  status: "ACTIVE",
  balance: "500.00",
  available: "500.00",
  earmarked: "0.00",
  earmarksOverdrawn: false,
  openingBalanceEditable: false,
  currency: "USD",
  includeInOverview: true,
  creditCard: null,
  installments: null,
  paymentObligationId: null,
  createdAt: "2026-01-01T00:00:00Z",
};
const cardAccount: ApiSchemas["Account"] = {
  ...account,
  id: card,
  name: "Card",
  type: "CREDIT_CARD",
  class: "LIABILITY",
  balance: "0.00",
  creditCard: {
    color: "green",
    limit: "1000.00",
    statementDay: 5,
    paymentDueDay: 20,
  },
};
const categories: ApiSchemas["Category"][] = [
  { id: food, name: "Food", kind: "EXPENSE", active: true },
];

function obligation(
  id: string,
  name: string,
  expectedAmount: string,
  overrides: Partial<ApiSchemas["Obligation"]> = {},
): ApiSchemas["Obligation"] {
  return {
    id,
    name,
    currency: "USD",
    expectedAmount,
    categoryId: food,
    suggestedAccountId: wallet,
    loanAccountId: null,
    cardAccountId: null,
    recurrence: { frequency: "MONTHLY", interval: 1, dayOfMonth: 17 },
    startDate: "2026-01-01",
    endDate: null,
    status: "ACTIVE",
    reminderEnabled: false,
    reminderDays: null,
    createdAt: "2026-01-01T00:00:00Z",
    updatedAt: "2026-01-01T00:00:00Z",
    ...overrides,
  };
}

function occurrence(
  id: string,
  obligationId: string,
  dueDate: string,
  expectedAmount: string,
  overrides: Partial<ApiSchemas["ObligationOccurrence"]> = {},
): ApiSchemas["ObligationOccurrence"] {
  return {
    id,
    obligationId,
    dueDate,
    expectedAmount,
    currency: "USD",
    status: "PENDING",
    transactionId: null,
    paidAmount: null,
    paidAt: null,
    cardInstallmentsDue: null,
    ...overrides,
  };
}

function baseObligations(): ApiSchemas["Obligation"][] {
  return [
    obligation(rentId, "Rent", "900.00"),
    obligation(internetId, "Internet", "45.50"),
    obligation(mobileId, "Mobile", "45.50"),
    obligation(gymId, "Gym", "30.00", {
      recurrence: { frequency: "WEEKLY", interval: 1, dayOfWeek: 7 },
    }),
  ];
}

function baseOccurrences(): ApiSchemas["ObligationOccurrence"][] {
  return [
    occurrence(occOverdue, rentId, "2026-12-16", "900.00"),
    occurrence(occToday, internetId, "2026-12-17", "45.50"),
    occurrence(occWeek, gymId, "2026-12-20", "30.00"),
    occurrence(occMonth, mobileId, "2027-01-10", "45.50"),
    occurrence(occLater, rentId, "2027-03-15", "900.00"),
    occurrence(occPaid, internetId, "2026-12-10", "45.50", {
      status: "PAID",
      transactionId: linkedMovementId,
      paidAmount: "45.50",
      paidAt: "2026-12-10T12:00:00Z",
    }),
    occurrence(occSkipped, internetId, "2026-12-11", "30.00", {
      status: "SKIPPED",
    }),
  ];
}

function movement(
  id: string,
  type: ApiSchemas["Movement"]["type"],
  amount: string,
  description: string | null,
  overrides: Partial<ApiSchemas["Movement"]> = {},
): ApiSchemas["Movement"] {
  return {
    id,
    type,
    accountId: wallet,
    counterAccountId: type === "CARD_PAYMENT" ? card : null,
    categoryId: type === "EXPENSE" ? food : null,
    amount,
    currency: "USD",
    effectiveDate: "2026-12-15",
    description,
    reversalOf: null,
    reversedBy: null,
    obligationPayment: null,
    adjustment: null,
    loanPayment: null,
    receivableCollection: null,
    installmentPlan: null,
    createdAt: "2026-12-15T12:00:00Z",
    ...overrides,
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
};

function show(
  options: {
    path?: string;
    locale?: "es" | "en";
    obligations?: ApiSchemas["Obligation"][];
    occurrences?: ApiSchemas["ObligationOccurrence"][];
    transactions?: ApiSchemas["Movement"][];
    remindersEnabled?: boolean;
    paginate?: boolean;
    read?: (call: Call) => Response | Promise<Response> | undefined;
    write?: (call: Call) => Response | Promise<Response> | undefined;
  } = {},
) {
  const state = {
    obligations: (options.obligations ?? baseObligations()).map((item) => ({
      ...item,
    })),
    occurrences: (options.occurrences ?? baseOccurrences()).map((item) => ({
      ...item,
    })),
    transactions: (
      options.transactions ?? [
        movement("tx-eligible", "EXPENSE", "45.50", "Supermarket"),
        movement("tx-card", "CARD_PAYMENT", "20.00", "Card payment", {
          effectiveDate: "2026-12-14",
        }),
        movement("tx-reversed", "EXPENSE", "12.00", "Reversed", {
          reversedBy: "tx-reversal",
        }),
        movement(linkedMovementId, "EXPENSE", "45.50", "Already linked", {
          effectiveDate: "2026-12-10",
          obligationPayment: {
            occurrenceId: occPaid,
            obligationId: internetId,
            obligationName: "Internet",
            dueDate: "2026-12-10",
          },
        }),
      ]
    ).map((item) => ({ ...item })),
  };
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
      body:
        request.method === "GET" || request.method === "DELETE"
          ? undefined
          : request.body
            ? await request.json()
            : undefined,
      key: request.headers.get("Idempotency-Key"),
    };
    calls.push(call);
    const override = call.method === "GET" ? options.read?.(call) : undefined;
    if (override) return override;
    if (call.method === "GET") {
      switch (call.path) {
        case "/api/v1/auth/session":
          return Response.json({ userId: "owner" });
        case "/api/v1/me/profile":
          return Response.json({
            email: "test@example.test",
            displayName: null,
            preferredLocale: options.locale ?? "en",
            timeZone: "America/El_Salvador",
            remindersEnabled: options.remindersEnabled ?? true,
            emailVerified: true,
          });
        case "/api/v1/spaces":
          return Response.json([
            { id: "household", kind: "HOUSEHOLD", role: "OWNER" },
            {
              id: spaceId,
              kind: "PERSONAL",
              role: "OWNER",
              currencyCode: "USD",
            },
          ]);
        case base + "/obligations":
          return Response.json({
            obligations: state.obligations,
            nextCursor: null,
          });
        case summaryPath:
          return Response.json({
            month: [
              { currency: "USD", pendingMinor: "97550", pendingCount: 3 },
            ],
            overdueCount: 1,
          } satisfies ApiSchemas["ObligationOccurrenceSummary"]);
        case base + "/obligation-occurrences": {
          let items = state.occurrences.filter(
            (item) =>
              item.dueDate >= call.query.from! &&
              item.dueDate <= call.query.to! &&
              (!call.query.status || item.status === call.query.status),
          );
          items = [...items].sort((a, b) =>
            a.dueDate === b.dueDate
              ? a.id.localeCompare(b.id)
              : a.dueDate.localeCompare(b.dueDate),
          );
          if (
            options.paginate &&
            call.query.status === "PENDING" &&
            call.query.from === defaultFrom &&
            call.query.to === defaultTo
          ) {
            if (call.query.cursor === "cursor-1") {
              return Response.json({
                occurrences: items.slice(2),
                nextCursor: null,
              });
            }
            return Response.json({
              occurrences: items.slice(0, 2),
              nextCursor: "cursor-1",
            });
          }
          return Response.json({ occurrences: items, nextCursor: null });
        }
        case base + "/accounts":
          return Response.json({ accounts: [account, cardAccount] });
        case base + "/categories":
          return Response.json({ categories });
        case base + "/transactions":
          return Response.json({
            transactions: state.transactions,
            nextCursor: null,
          });
        case base + "/budgets":
          return Response.json({ budgets: [] });
        case base + "/reminders":
          return Response.json({
            reminders: [],
            count: 0,
            nextCursor: null,
          });
      }
    }
    const writeOverride = options.write?.(call);
    if (writeOverride) return writeOverride;
    if (call.method === "POST" && call.path === base + "/obligations") {
      const body = call.body as ApiSchemas["CreateObligationRequest"];
      const created: ApiSchemas["Obligation"] = {
        id: "0193d88a-9e4b-7ade-9856-a9c7ba23e6d1",
        name: body.name,
        currency: "USD",
        expectedAmount: body.expectedAmount,
        categoryId: body.categoryId ?? null,
        suggestedAccountId: body.suggestedAccountId ?? null,
        loanAccountId: body.loanAccountId ?? null,
        cardAccountId: body.cardAccountId ?? null,
        recurrence: body.recurrence,
        startDate: body.startDate,
        endDate: body.endDate ?? null,
        status: body.status ?? "ACTIVE",
        reminderEnabled: body.reminderEnabled ?? false,
        reminderDays: body.reminderDays ?? null,
        createdAt: "2026-12-17T12:00:00Z",
        updatedAt: "2026-12-17T12:00:00Z",
      };
      state.obligations.push(created);
      return Response.json(created, { status: 201 });
    }
    if (call.path.startsWith(base + "/obligations/")) {
      const id = call.path.slice((base + "/obligations/").length);
      const item = state.obligations.find((entry) => entry.id === id);
      if (call.method === "GET" && item) return Response.json(item);
      if (call.method === "PATCH" && item) {
        const body = call.body as ApiSchemas["UpdateObligationRequest"];
        if (body.status) item.status = body.status;
        if (body.name) item.name = body.name;
        if (body.expectedAmount) item.expectedAmount = body.expectedAmount;
        return new Response(null, { status: 204 });
      }
      if (call.method === "DELETE" && item) {
        item.status = "ARCHIVED";
        return new Response(null, { status: 204 });
      }
    }
    if (call.path.startsWith(base + "/obligation-occurrences/")) {
      const rest = call.path.slice((base + "/obligation-occurrences/").length);
      const [id, action] = rest.split("/");
      const item = state.occurrences.find((entry) => entry.id === id);
      if (call.method === "PATCH" && !action && item) {
        item.expectedAmount = (
          call.body as ApiSchemas["AdjustOccurrenceRequest"]
        ).expectedAmount;
        return new Response(null, { status: 204 });
      }
      if (call.method === "POST" && action === "pay" && item) {
        item.status = "PAID";
        item.transactionId = "tx-new";
        item.paidAmount = (
          call.body as ApiSchemas["PayOccurrenceRequest"]
        ).amount;
        item.paidAt = "2026-12-17T12:00:00Z";
        return new Response(null, { status: 204 });
      }
      if (call.method === "POST" && action === "card-payment" && item) {
        item.status = "PAID";
        item.transactionId = "tx-card-new";
        item.paidAmount = (
          call.body as ApiSchemas["CardPaymentRequest"]
        ).amount;
        item.paidAt = "2026-12-17T12:00:00Z";
        return new Response(null, { status: 204 });
      }
      if (call.method === "POST" && action === "link" && item) {
        item.status = "PAID";
        item.transactionId = (
          call.body as ApiSchemas["LinkOccurrenceRequest"]
        ).transactionId;
        item.paidAmount = item.expectedAmount;
        item.paidAt = "2026-12-17T12:00:00Z";
        return new Response(null, { status: 204 });
      }
      if (call.method === "DELETE" && action === "link" && item) {
        item.status = "PENDING";
        item.transactionId = null;
        item.paidAmount = null;
        item.paidAt = null;
        return new Response(null, { status: 204 });
      }
      if (call.method === "POST" && action === "skip" && item) {
        item.status = "SKIPPED";
        return new Response(null, { status: 204 });
      }
      if (call.method === "DELETE" && action === "skip" && item) {
        item.status = "PENDING";
        return new Response(null, { status: 204 });
      }
    }
    throw new Error(`Unexpected request ${call.method} ${call.path}`);
  });

  const router = makeRouter(
    "en",
    createMemoryHistory({ initialEntries: [options.path ?? "/app/payments"] }),
  );
  render(<RouterProvider router={router} />);
  return { calls, router };
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date("2026-12-18T02:00:00Z"));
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

it("groups occurrences with the profile timezone, marks overdue, and shows real summary totals", async () => {
  const { calls } = show();

  expect(await screen.findByRole("heading", { name: "Overdue" })).toBeVisible();
  const headings = screen
    .getAllByRole("heading", { level: 3 })
    .map((heading) => heading.textContent);
  expect(headings).toEqual([
    "Overdue",
    "Today",
    "Next 7 days",
    "Next 30 days",
    "Later",
  ]);
  const todaySection = screen
    .getByRole("heading", { name: "Today" })
    .closest("section")!;
  expect(within(todaySection).getByText("Internet")).toBeVisible();
  expect(within(todaySection).getByText("Dec 17, 2026")).toBeVisible();
  expect(within(todaySection).queryByText("Overdue")).not.toBeInTheDocument();
  const overdueSection = screen
    .getByRole("heading", { name: "Overdue" })
    .closest("section")!;
  expect(within(overdueSection).getByText("Rent")).toBeVisible();
  expect(within(overdueSection).getAllByText("Overdue")).toHaveLength(2);
  expect(within(overdueSection).getByText("Dec 16, 2026")).toBeVisible();

  expect(await screen.findByText("$975.50")).toBeVisible();
  const summary = screen.getByRole("region", { name: "Payment summary" });
  expect(within(summary).getByText("Pending this month")).toBeVisible();
  expect(within(summary).getByText("Overdue")).toBeVisible();
  expect(within(summary).getByText("1")).toBeVisible();
  expect(screen.getByLabelText("Status")).toHaveValue("PENDING");
  expect(calls.filter((call) => call.path === summaryPath)).toMatchObject([
    {
      method: "GET",
      query: {
        monthFrom: "2026-12-01",
        monthTo: "2026-12-31",
        overdueFrom: defaultFrom,
        overdueTo: addDays(today, -1),
      },
    },
  ]);
  expect(
    calls.filter((call) => call.path === base + "/obligation-occurrences"),
  ).toMatchObject([
    {
      method: "GET",
      query: { from: defaultFrom, to: defaultTo, status: "PENDING" },
    },
  ]);
});

it("renders complete totals by currency independently of list pages and status", async () => {
  const { calls } = show({
    paginate: true,
    read: (call) => {
      if (call.path !== summaryPath) return;
      return Response.json({
        month: [
          { currency: "MXN", pendingMinor: "12345", pendingCount: 2 },
          {
            currency: "USD",
            pendingMinor: "9007199254740993",
            pendingCount: 5001,
          },
        ],
        overdueCount: 5012,
      });
    },
  });
  const summary = within(
    await screen.findByRole("region", { name: "Payment summary" }),
  );
  expect(await summary.findByText("5012")).toBeVisible();
  expect(summary.getByText("MX$123.45")).toBeVisible();
  expect(summary.getByText("$90,071,992,547,409.93")).toBeVisible();
  expect(summary.getByText("Pending this month")).toBeVisible();
  expect(summary.getByText("Overdue")).toBeVisible();
  expect(screen.getByRole("button", { name: "Load more" })).toBeVisible();
  fireEvent.change(screen.getByLabelText("Status"), { target: { value: "" } });
  await waitFor(() =>
    expect(screen.getByLabelText("Show paid and skipped")).toBeChecked(),
  );
  expect(screen.getByLabelText("Status")).toHaveValue("");
  await waitFor(() =>
    expect(
      calls.some(
        (call) =>
          call.path === base + "/obligation-occurrences" &&
          call.query.from === defaultFrom &&
          call.query.to === defaultTo &&
          !call.query.status,
      ),
    ).toBe(true),
  );
  expect(calls.filter((call) => call.path === summaryPath)).toHaveLength(1);
});

it("keeps the list usable while the summary loads, fails and retries with an empty month", async () => {
  let resolve!: (response: Response) => void;
  const pending = new Promise<Response>((done) => {
    resolve = done;
  });
  let attempts = 0;
  const { calls } = show({
    read: (call) => {
      if (call.path !== summaryPath) return;
      if (++attempts === 1) return pending;
      return Response.json({ month: [], overdueCount: 0 });
    },
  });
  expect(await screen.findByRole("heading", { name: "Overdue" })).toBeVisible();
  const loading = screen.getByRole("region", { name: "Payment summary" });
  expect(loading.querySelector(".ui-loading--summary")).toHaveAttribute(
    "aria-busy",
    "true",
  );
  resolve(failure(500, "INTERNAL_ERROR"));
  expect(
    await screen.findByText("We couldn't load the summary."),
  ).toBeVisible();
  expect(screen.getByRole("heading", { name: "Overdue" })).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Try again" }));
  expect(await screen.findByText("$0.00")).toBeVisible();
  expect(calls.filter((call) => call.path === summaryPath)).toHaveLength(2);
  expect(
    calls.filter((call) => call.path === base + "/obligation-occurrences"),
  ).toHaveLength(1);
});

it("drops hostile and oversized search parameters from the route", async () => {
  const hostile = new URLSearchParams({
    tab: "<script>",
    status: "<script>",
    from: "2026-13-99",
    to: "2026-12-32",
    showClosed: "maybe",
  });
  const first = show({ path: "/app/payments?" + hostile.toString() });
  expect(await screen.findByRole("heading", { name: "Overdue" })).toBeVisible();
  expect(first.router.state.location.search).toEqual({
    tab: undefined,
    status: undefined,
    showClosed: undefined,
    from: undefined,
    to: undefined,
  });
  expect(
    first.calls.some((call) =>
      Object.values(call.query).some((value) => value.includes("<script>")),
    ),
  ).toBe(false);

  const oversized = show({
    path: "/app/payments?from=2026-01-01&to=2027-12-31",
  });
  expect(await screen.findByRole("heading", { name: "Overdue" })).toBeVisible();
  expect(oversized.router.state.location.search).not.toHaveProperty("from");
  expect(oversized.router.state.location.search).not.toHaveProperty("to");
  expect(
    oversized.calls.some(
      (call) =>
        call.path === base + "/obligation-occurrences" &&
        call.query.from === "2026-01-01",
    ),
  ).toBe(false);
});

it("loads more occurrences through the cursor", async () => {
  const { calls } = show({ paginate: true, path: "/app/payments" });
  expect(await screen.findByRole("heading", { name: "Overdue" })).toBeVisible();
  const loadMore = screen.getByRole("button", { name: "Load more" });
  fireEvent.click(loadMore);
  expect(
    await screen.findByRole("heading", { name: "Next 30 days" }),
  ).toBeVisible();
  expect(
    calls.some(
      (call) =>
        call.path === base + "/obligation-occurrences" &&
        call.query.cursor === "cursor-1" &&
        call.query.from === defaultFrom &&
        call.query.to === defaultTo,
    ),
  ).toBe(true);
});

it("keeps a stable Idempotency-Key when paying retries after a server error", async () => {
  let attempts = 0;
  const { calls, router } = show({
    read: (call) => {
      if (call.path === summaryPath && attempts === 2)
        return Response.json({
          month: [{ currency: "USD", pendingMinor: "93000", pendingCount: 2 }],
          overdueCount: 1,
        });
    },
    write: (call) => {
      if (call.path.endsWith("/pay")) {
        attempts++;
        if (attempts === 1) return failure(500, "INTERNAL_ERROR");
      }
      return undefined;
    },
  });
  const expectInvalidation = watchDashboardInvalidation(
    router.options.context.queryClient,
    spaceId,
  );
  fireEvent.click(
    await screen.findByRole("button", { name: "Pay · Internet" }),
  );
  const dialog = within(
    await screen.findByRole("dialog", { name: "Pay · Internet" }),
  );
  expect(dialog.getByLabelText("Account")).toHaveValue(wallet);
  expect(dialog.getByText("My space · Private")).toBeVisible();
  expect(dialog.getByLabelText("Category")).toHaveValue(food);
  expect(dialog.getByLabelText("Amount (USD)")).toHaveValue("45.50");
  expect(dialog.getByLabelText("Effective date")).toHaveValue(today);

  fireEvent.click(dialog.getByRole("button", { name: "Pay" }));
  expect(
    await dialog.findByText("We couldn't complete the action. Try again."),
  ).toBeVisible();
  fireEvent.click(dialog.getByRole("button", { name: "Try again" }));
  expect(await screen.findByText("Payment recorded.")).toBeVisible();
  await expectInvalidation();
  await waitFor(() =>
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
  );

  const payCalls = calls.filter((call) => call.path.endsWith("/pay"));
  expect(payCalls).toHaveLength(2);
  expect(payCalls[0]?.key).toBe(payCalls[1]?.key);
  expect(payCalls[1]).toMatchObject({
    path: `${base}/obligation-occurrences/${occToday}/pay`,
    body: {
      accountId: wallet,
      categoryId: food,
      amount: "45.50",
      effectiveDate: today,
    },
  });
  expect(await screen.findByText("$930.00")).toBeVisible();
  expect(calls.filter((call) => call.path === summaryPath)).toHaveLength(2);
  expect(
    calls.filter(
      (call) =>
        call.method === "GET" && call.path === base + "/obligation-occurrences",
    ),
  ).toHaveLength(2);
});

it("sends a normalized optional description when paying", async () => {
  const { calls } = show();
  fireEvent.click(
    await screen.findByRole("button", { name: "Pay · Internet" }),
  );
  const dialog = within(
    await screen.findByRole("dialog", { name: "Pay · Internet" }),
  );
  const description = dialog.getByLabelText("Description (optional)");
  expect(description).toHaveValue("");
  fireEvent.change(description, {
    target: { value: "  Cafe\u0301 pagado  " },
  });
  fireEvent.click(dialog.getByRole("button", { name: "Pay" }));
  expect(await screen.findByText("Payment recorded.")).toBeVisible();
  expect(calls.find((call) => call.path.endsWith("/pay"))?.body).toMatchObject({
    description: "Café pagado",
  });
});

it("rejects an invalid payment description before sending", async () => {
  const { calls } = show();
  fireEvent.click(
    await screen.findByRole("button", { name: "Pay · Internet" }),
  );
  const dialog = within(
    await screen.findByRole("dialog", { name: "Pay · Internet" }),
  );
  fireEvent.change(dialog.getByLabelText("Description (optional)"), {
    target: { value: "a\u200Db" },
  });
  fireEvent.click(dialog.getByRole("button", { name: "Pay" }));
  expect(
    dialog.getByText("Enter a description of 1 to 500 graphic characters."),
  ).toBeVisible();
  expect(calls.some((call) => call.path.endsWith("/pay"))).toBe(false);
});

it("handles a 409 when paying and replaces the key on a new attempt", async () => {
  let attempts = 0;
  const { calls } = show({
    write: (call) => {
      if (call.path.endsWith("/pay")) {
        attempts++;
        if (attempts === 1) return failure(409, "OBLIGATION_STATE_CONFLICT");
      }
      return undefined;
    },
  });
  fireEvent.click(
    await screen.findByRole("button", { name: "Pay · Internet" }),
  );
  const dialog = within(
    await screen.findByRole("dialog", { name: "Pay · Internet" }),
  );
  fireEvent.click(dialog.getByRole("button", { name: "Pay" }));
  expect(
    await dialog.findByText(
      "The occurrence changed state. Refresh the list and try again.",
    ),
  ).toBeVisible();
  expect(screen.queryByText("PRIVATE RAW ERROR")).not.toBeInTheDocument();
  fireEvent.click(dialog.getByRole("button", { name: "Pay" }));
  expect(await screen.findByText("Payment recorded.")).toBeVisible();
  const keys = calls
    .filter((call) => call.path.endsWith("/pay"))
    .map((call) => call.key);
  expect(keys).toHaveLength(2);
  expect(keys[0]).not.toBe(keys[1]);
});

it.each([
  [429, "RATE_LIMITED", /Too many attempts/],
  [503, "TRANSIENT_CONFLICT", /The information changed/],
] as const)(
  "waits for Retry-After on a %i payment response",
  async (status, code, label) => {
    let attempts = 0;
    const { calls } = show({
      write: (call) => {
        if (call.path.endsWith("/pay")) {
          attempts++;
          if (attempts === 1)
            return failure(status, code, [], { "Retry-After": "1" });
        }
        return undefined;
      },
    });
    fireEvent.click(
      await screen.findByRole("button", { name: "Pay · Internet" }),
    );
    const dialog = within(
      await screen.findByRole("dialog", { name: "Pay · Internet" }),
    );
    fireEvent.click(dialog.getByRole("button", { name: "Pay" }));
    expect(await dialog.findByRole("group", { name: label })).toBeVisible();
    expect(dialog.getByRole("button", { name: "Pay" })).toBeDisabled();
    act(() => vi.setSystemTime(new Date("2026-12-18T02:00:01.5Z")));
    await waitFor(
      () => expect(dialog.getByRole("button", { name: "Pay" })).toBeEnabled(),
      { timeout: 3000 },
    );
    fireEvent.click(dialog.getByRole("button", { name: "Pay" }));
    expect(await screen.findByText("Payment recorded.")).toBeVisible();
    const payments = calls.filter((call) => call.path.endsWith("/pay"));
    expect(payments[0]?.key).toBeTruthy();
    expect(payments[1]?.key).toBe(payments[0]?.key);
  },
);

it("links an eligible movement, skips an occurrence, and undoes the skip", async () => {
  const { calls } = show();
  fireEvent.click(
    await screen.findByRole("button", { name: "Link movement · Internet" }),
  );
  const dialog = within(
    await screen.findByRole("dialog", { name: "Link movement · Internet" }),
  );
  expect(await dialog.findByText("Supermarket")).toBeVisible();
  expect(dialog.queryByText("Card payment")).not.toBeInTheDocument();
  expect(dialog.queryByText("Reversed")).not.toBeInTheDocument();
  expect(dialog.queryByText("Already linked")).not.toBeInTheDocument();
  expect(
    calls.filter(
      (call) =>
        call.path === base + "/obligation-occurrences" &&
        call.query.status === "PAID",
    ),
  ).toHaveLength(0);

  fireEvent.change(dialog.getByLabelText("Search movements"), {
    target: { value: "card" },
  });
  expect(dialog.queryByText("Supermarket")).not.toBeInTheDocument();
  expect(dialog.queryByText("Card payment")).not.toBeInTheDocument();
  fireEvent.change(dialog.getByLabelText("Search movements"), {
    target: { value: "super" },
  });
  const select = dialog.getByRole("button", { name: /Supermarket/ });
  fireEvent.click(select);
  expect(select).toHaveAttribute("aria-pressed", "true");
  fireEvent.click(dialog.getByRole("button", { name: "Link movement" }));
  expect(await screen.findByText("Movement linked.")).toBeVisible();
  const linkCall = calls.find((call) => call.path.endsWith("/link"));
  expect(linkCall).toMatchObject({
    method: "POST",
    path: `${base}/obligation-occurrences/${occToday}/link`,
    body: { transactionId: "tx-eligible" },
  });
  expect(linkCall?.key).toMatch(/^[0-9a-f-]{36}$/);

  fireEvent.click(screen.getByLabelText("Show paid and skipped"));
  await waitFor(() =>
    expect(
      calls.some(
        (call) =>
          call.path === base + "/obligation-occurrences" &&
          call.query.status === undefined &&
          call.method === "GET",
      ),
    ).toBe(true),
  );
  const skip = await screen.findByRole("button", { name: "Skip · Gym" });
  fireEvent.click(skip);
  expect(await screen.findByText("Occurrence skipped.")).toBeVisible();
  expect(
    calls.find(
      (call) =>
        call.method === "POST" &&
        call.path === `${base}/obligation-occurrences/${occWeek}/skip`,
    ),
  ).toBeDefined();
  const undo = await screen.findByRole("button", {
    name: "Undo skip · Gym",
  });
  fireEvent.click(undo);
  expect(await screen.findByText("Skip undone.")).toBeVisible();
  expect(
    calls.find(
      (call) =>
        call.method === "DELETE" &&
        call.path === `${base}/obligation-occurrences/${occWeek}/skip`,
    ),
  ).toBeDefined();
  expect(
    await screen.findByRole("button", { name: "Skip · Gym" }),
  ).toBeVisible();
});

it("validates and creates an obligation using string amounts and recurrence bounds", async () => {
  const { calls } = show({ path: "/app/payments?tab=obligations" });
  fireEvent.click(
    await screen.findByRole("button", { name: "New obligation" }),
  );
  const dialog = within(screen.getByRole("dialog", { name: "New obligation" }));
  const name = dialog.getByLabelText("Name");
  const save = dialog.getByRole("button", { name: "Save obligation" });
  fireEvent.click(save);
  expect(name).toHaveAttribute("aria-invalid", "true");
  expect(name).toHaveFocus();
  const nameError = dialog.getByText("Enter a name.");
  expect(name.getAttribute("aria-describedby")?.split(" ")).toContain(
    nameError.id,
  );
  expect(calls.some((call) => call.method === "POST")).toBe(false);

  fireEvent.change(name, { target: { value: "Water" } });
  fireEvent.change(dialog.getByLabelText("Expected amount (USD)"), {
    target: { value: "abc" },
  });
  fireEvent.change(dialog.getByLabelText("Every"), {
    target: { value: "13" },
  });
  fireEvent.change(dialog.getByLabelText("Day of month"), {
    target: { value: "32" },
  });
  fireEvent.click(save);
  expect(
    await dialog.findByText("Enter a valid amount with up to 2 decimals."),
  ).toBeVisible();
  expect(dialog.getByText("Enter a whole number from 1 to 12.")).toBeVisible();
  expect(dialog.getByText("Enter a day from 1 to 31.")).toBeVisible();
  expect(calls.some((call) => call.method === "POST")).toBe(false);

  fireEvent.change(dialog.getByLabelText("Expected amount (USD)"), {
    target: { value: "12,5" },
  });
  fireEvent.change(dialog.getByLabelText("Every"), {
    target: { value: "2" },
  });
  fireEvent.change(dialog.getByLabelText("Day of month"), {
    target: { value: "31" },
  });
  expect(dialog.getByRole("heading", { name: "Upcoming dates" })).toBeVisible();
  expect(dialog.getByText("Feb 28, 2027")).toBeVisible();
  expect(
    dialog.getByText(/Preview calculated in your browser for guidance/),
  ).toBeVisible();
  fireEvent.click(save);
  expect(await screen.findByText("Obligation saved.")).toBeVisible();
  await waitFor(() =>
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
  );
  const create = calls.find(
    (call) => call.method === "POST" && call.path === base + "/obligations",
  );
  expect(create?.key).toMatch(/^[0-9a-f-]{36}$/);
  const body = create?.body as ApiSchemas["CreateObligationRequest"];
  expect(body.name).toBe("Water");
  expect(typeof body.expectedAmount).toBe("string");
  expect(body.expectedAmount).toBe("12.50");
  expect(body.recurrence).toEqual({
    frequency: "MONTHLY",
    interval: 2,
    dayOfMonth: 31,
  });
  expect(body.startDate).toBe(today);
  expect(body.status).toBe("ACTIVE");
  expect(body.reminderEnabled).toBe(false);
  expect(body.reminderDays).toBeNull();
});

it("switches conditional recurrence fields and validates yearly days", async () => {
  show({ path: "/app/payments?tab=obligations" });
  fireEvent.click(
    await screen.findByRole("button", { name: "New obligation" }),
  );
  const dialog = within(screen.getByRole("dialog", { name: "New obligation" }));
  fireEvent.change(dialog.getByLabelText("Frequency"), {
    target: { value: "WEEKLY" },
  });
  expect(dialog.getByLabelText("Day of week")).toBeVisible();
  expect(dialog.queryByLabelText("Day of month")).not.toBeInTheDocument();
  fireEvent.change(dialog.getByLabelText("Frequency"), {
    target: { value: "YEARLY" },
  });
  expect(dialog.getByLabelText("Month")).toBeVisible();
  expect(dialog.getByLabelText("Day of month")).toBeVisible();
  fireEvent.change(dialog.getByLabelText("Month"), {
    target: { value: "2" },
  });
  fireEvent.change(dialog.getByLabelText("Day of month"), {
    target: { value: "30" },
  });
  fireEvent.change(dialog.getByLabelText("Name"), {
    target: { value: "Insurance" },
  });
  fireEvent.change(dialog.getByLabelText("Expected amount (USD)"), {
    target: { value: "100" },
  });
  fireEvent.click(dialog.getByRole("button", { name: "Save obligation" }));
  expect(
    await dialog.findByText("Choose a valid day for the selected month."),
  ).toBeVisible();
});

it("edits, pauses, resumes, and archives an obligation", async () => {
  const { calls } = show({ path: "/app/payments?tab=obligations" });
  fireEvent.click(
    await screen.findByRole("button", { name: "Pause · Internet" }),
  );
  expect(await screen.findByText("Obligation paused.")).toBeVisible();
  expect(
    calls.find(
      (call) =>
        call.method === "PATCH" &&
        call.path === `${base}/obligations/${internetId}`,
    )?.body,
  ).toEqual({ status: "PAUSED" });
  fireEvent.click(
    await screen.findByRole("button", { name: "Resume · Internet" }),
  );
  expect(await screen.findByText("Obligation resumed.")).toBeVisible();
  expect(
    calls
      .filter(
        (call) =>
          call.method === "PATCH" &&
          call.path === `${base}/obligations/${internetId}`,
      )
      .map((call) => call.body),
  ).toEqual([{ status: "PAUSED" }, { status: "ACTIVE" }]);

  fireEvent.click(
    await screen.findByRole("button", { name: "Archive · Internet" }),
  );
  const confirm = within(
    screen.getByRole("dialog", { name: "Archive obligation" }),
  );
  fireEvent.click(confirm.getByRole("button", { name: "Archive" }));
  expect(await screen.findByText("Obligation archived.")).toBeVisible();
  expect(
    calls.find(
      (call) =>
        call.method === "DELETE" &&
        call.path === `${base}/obligations/${internetId}`,
    ),
  ).toBeDefined();
  expect(
    (await screen.findAllByText("Archived")).length,
  ).toBeGreaterThanOrEqual(1);
});

it("shows the empty CTA and opens the first obligation form", async () => {
  show({
    path: "/app/payments",
    obligations: [],
    occurrences: [],
  });
  expect(
    await screen.findByRole("heading", {
      name: "You don't have recurring obligations yet.",
    }),
  ).toBeVisible();
  fireEvent.click(
    screen.getByRole("button", { name: "Create your first obligation" }),
  );
  expect(
    await screen.findByRole("dialog", { name: "New obligation" }),
  ).toBeVisible();
});

it("shows a retryable error state and recovers", async () => {
  let failed = false;
  const { calls } = show({
    read: (call) => {
      if (
        call.path === base + "/obligation-occurrences" &&
        call.query.to === defaultTo &&
        call.query.status === "PENDING" &&
        !failed
      ) {
        failed = true;
        return failure(503, "AUTH_UNAVAILABLE");
      }
      return undefined;
    },
  });
  expect(
    await screen.findByText("We couldn't load payments. Try again."),
  ).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Try again" }));
  expect(await screen.findByRole("heading", { name: "Overdue" })).toBeVisible();
  expect(
    calls.filter(
      (call) =>
        call.method === "GET" &&
        call.path === base + "/obligation-occurrences" &&
        call.query.to === defaultTo &&
        call.query.status === "PENDING",
    ).length,
  ).toBeGreaterThanOrEqual(2);
});

it("does not poll reminders on the overview when the global preference is disabled", async () => {
  const { calls } = show({ path: "/app", remindersEnabled: false });
  await screen.findByRole("link", { name: /View all payments/ });
  expect(calls.some((call) => call.path === base + "/reminders")).toBe(false);
  expect(
    await screen.findByRole("button", { name: "Reminders disabled" }),
  ).toBeVisible();
});

it("shows a compact upcoming payments card on the overview", async () => {
  const { calls } = show({ path: "/app" });
  const link = await screen.findByRole("link", {
    name: /View all payments/,
  });
  expect(link).toHaveAttribute("href", "/app/payments");
  expect((await screen.findAllByText("Internet")).length).toBeGreaterThan(0);
  expect(screen.getAllByText(/· Pending/).length).toBeGreaterThan(0);
  expect(document.querySelector(`time[datetime="${today}"]`)).toBeTruthy();
  expect(
    screen.getAllByRole("heading", { name: "Upcoming payments" }),
  ).toHaveLength(1);
  expect(
    calls.some(
      (call) =>
        call.path === base + "/obligation-occurrences" &&
        call.query.status === "PENDING" &&
        call.query.from === today,
    ),
  ).toBe(true);
});

it("adjusts an expected amount and unlinks a paid occurrence", async () => {
  const { calls } = show();
  fireEvent.click(
    await screen.findByRole("button", { name: "Adjust amount · Internet" }),
  );
  let dialog = within(screen.getByRole("dialog", { name: "Adjust amount" }));
  fireEvent.change(dialog.getByLabelText("Amount (USD)"), {
    target: { value: "50,5" },
  });
  fireEvent.click(dialog.getByRole("button", { name: "Save" }));
  expect(await screen.findByText("Amount updated.")).toBeVisible();
  expect(
    calls.find(
      (call) =>
        call.method === "PATCH" &&
        call.path === `${base}/obligation-occurrences/${occToday}`,
    )?.body,
  ).toEqual({ expectedAmount: "50.50" });
  await waitFor(() =>
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
  );

  fireEvent.click(screen.getByLabelText("Show paid and skipped"));
  const viewMovement = await screen.findByRole("link", {
    name: "View movement · Internet",
  });
  expect(viewMovement).toHaveAttribute(
    "href",
    `/app/activity?movementId=${linkedMovementId}`,
  );
  fireEvent.click(
    await screen.findByRole("button", { name: "Unlink · Internet" }),
  );
  dialog = within(screen.getByRole("dialog", { name: "Unlink movement" }));
  fireEvent.click(dialog.getByRole("button", { name: "Unlink" }));
  expect(await screen.findByText("Occurrence unlinked.")).toBeVisible();
  expect(
    calls.find(
      (call) =>
        call.method === "DELETE" &&
        call.path === `${base}/obligation-occurrences/${occPaid}/link`,
    ),
  ).toBeDefined();
});

it("registers every obligation and payment message in both locales", () => {
  expect(Object.keys(obligationMessages.es).sort()).toEqual(
    Object.keys(obligationMessages.en).sort(),
  );
  expect(Object.keys(messages.en).sort()).toEqual(
    Object.keys(messages.es).sort(),
  );
  for (const [key, value] of Object.entries(obligationMessages.es)) {
    expect(messages.es[key as keyof typeof obligationMessages.es]).toBe(value);
    expect(messages.en[key as keyof typeof obligationMessages.en]).toBe(
      obligationMessages.en[key as keyof typeof obligationMessages.en],
    );
    expect(value.trim()).not.toBe("");
  }
  for (const value of Object.values(obligationMessages.en)) {
    expect(value.trim()).not.toBe("");
  }
});

it("masks payment summary and occurrence amounts", async () => {
  show();
  await screen.findByText("$975.50");
  fireEvent.click(screen.getByRole("button", { name: "Hide amounts" }));
  const summary = screen.getByRole("region", { name: "Payment summary" });
  expect(within(summary).getByText("$••••")).toBeVisible();
  expect(within(summary).getByText("Amount hidden")).toBeInTheDocument();
  expect(document.body.innerHTML).not.toContain("$975.50");
  expect(screen.getAllByText("$••••").length).toBeGreaterThan(1);
});

it("shows card installments due, a soft warning, and respects amount privacy", async () => {
  const cardObligation = obligation(coCard, "Card bill", "50.00", {
    cardAccountId: card,
  });
  const otherCardObligation = obligation(coCard2, "Card plans", "100.00", {
    cardAccountId: card,
  });
  show({
    obligations: [cardObligation, otherCardObligation],
    occurrences: [
      occurrence(occCardDue, coCard, today, "50.00", {
        cardInstallmentsDue: "75.00",
      }),
      occurrence(occCardPlans, coCard2, "2026-12-20", "100.00", {
        cardInstallmentsDue: "40.00",
      }),
      occurrence(
        "0193d88a-9e4b-7ade-9856-a9c7ba23e6c9",
        coCard,
        "2027-01-17",
        "50.00",
      ),
    ],
  });
  expect(await screen.findAllByText("Card bill")).not.toHaveLength(0);
  expect(screen.getByText("$75.00")).toBeVisible();
  expect(screen.getByText("$40.00")).toBeVisible();
  expect(
    screen.getByText(
      "Your installments this month exceed the expected amount.",
    ),
  ).toBeVisible();
  expect(screen.getAllByText(/Includes installments this month:/)).toHaveLength(
    2,
  );

  fireEvent.click(screen.getByRole("button", { name: "Hide amounts" }));
  expect(screen.getAllByText("Amount hidden").length).toBeGreaterThan(0);
  expect(document.body.innerHTML).not.toContain("75.00");
  expect(document.body.innerHTML).not.toContain("40.00");
  expect(
    screen.queryByText(
      "Your installments this month exceed the expected amount.",
    ),
  ).not.toBeInTheDocument();
});

it("pays a card-linked occurrence with a prefilled card payment dialog", async () => {
  const cardObligation = obligation(coCard, "Card bill", "50.00", {
    cardAccountId: card,
    suggestedAccountId: wallet,
  });
  const { calls } = show({
    obligations: [cardObligation],
    occurrences: [
      occurrence(occCardDue, coCard, today, "50.00", {
        cardInstallmentsDue: "75.00",
      }),
    ],
  });
  fireEvent.click(
    await screen.findByRole("button", { name: "Pay · Card bill" }),
  );
  const dialog = within(
    await screen.findByRole("dialog", { name: "Pay · Card bill" }),
  );
  expect(dialog.getByText("Card", { selector: "strong" })).toBeVisible();
  expect(
    dialog.queryByRole("option", { name: "Card" }),
  ).not.toBeInTheDocument();
  const account = dialog.getByLabelText("Account");
  expect(account).toHaveValue(wallet);
  expect(dialog.getByLabelText("Amount (USD)")).toHaveValue("50.00");
  expect(dialog.getByLabelText("Effective date")).toHaveValue(today);
  expect(dialog.getByText("Includes installments this month:")).toBeVisible();
  fireEvent.change(dialog.getByLabelText("Description (optional)"), {
    target: { value: "Card payment" },
  });
  fireEvent.click(dialog.getByRole("button", { name: "Pay" }));
  expect(await screen.findByText("Payment recorded.")).toBeVisible();
  const payment = calls.find((call) =>
    call.path.endsWith(`/obligation-occurrences/${occCardDue}/card-payment`),
  );
  expect(payment).toBeDefined();
  expect(payment?.key).toMatch(/^[0-9a-f-]{36}$/);
  expect(payment?.body).toEqual({
    accountId: wallet,
    amount: "50.00",
    effectiveDate: today,
    description: "Card payment",
  });
});

it("links a card when creating an obligation", async () => {
  const { calls } = show({
    path: "/app/payments?tab=obligations",
    obligations: [],
  });
  fireEvent.click(
    await screen.findByRole("button", { name: "New obligation" }),
  );
  const dialog = within(screen.getByRole("dialog", { name: "New obligation" }));
  fireEvent.change(dialog.getByLabelText("Name"), {
    target: { value: "Card bill" },
  });
  fireEvent.change(dialog.getByLabelText("Expected amount (USD)"), {
    target: { value: "50" },
  });
  fireEvent.change(
    dialog.getByLabelText("Card paid by this obligation (optional)"),
    { target: { value: card } },
  );
  fireEvent.click(dialog.getByRole("button", { name: "Save obligation" }));
  expect(await screen.findByText("Obligation saved.")).toBeVisible();
  const create = calls.find(
    (call) => call.method === "POST" && call.path === base + "/obligations",
  );
  const body = create?.body as ApiSchemas["CreateObligationRequest"];
  expect(body.cardAccountId).toBe(card);
  expect(body.loanAccountId).toBeNull();
});

it("blocks payment until the off-page obligation is resolved and retries a failed lookup", async () => {
  let resolve!: (response: Response) => void;
  const first = new Promise<Response>((done) => {
    resolve = done;
  });
  let attempts = 0;
  const { calls } = show({
    occurrences: [occurrence(occCardDue, coCard, today, "50.00")],
    read: ({ path }) => {
      if (path === base + "/obligations")
        return Response.json({
          obligations: Array.from({ length: 100 }, (_, i) =>
            obligation(String(i), "Other", "1.00"),
          ),
          nextCursor: "more",
        });
      if (path === base + "/obligations/" + coCard)
        return ++attempts === 1
          ? first
          : Response.json(
              obligation(coCard, "Card bill", "50.00", { cardAccountId: card }),
            );
    },
  });
  fireEvent.click(
    await screen.findByRole("button", { name: "Pay · Obligation" }),
  );
  expect(await screen.findByText("Checking payment type…")).toBeVisible();
  expect(screen.queryByRole("button", { name: "Pay" })).toBeNull();
  resolve(failure(500, "INTERNAL_ERROR"));
  fireEvent.click(await screen.findByRole("button", { name: "Try again" }));
  const dialog = within(
    await screen.findByRole("dialog", { name: "Pay · Card bill" }),
  );
  expect(dialog.getByText("Card", { selector: "strong" })).toBeVisible();
  fireEvent.click(dialog.getByRole("button", { name: "Pay" }));
  await screen.findByText("Payment recorded.");
  expect(
    calls.filter(({ method }) => method === "POST").map(({ path }) => path),
  ).toEqual([base + "/obligation-occurrences/" + occCardDue + "/card-payment"]);
});

it.each([false, true])(
  "reuses a payment key after reopening and reformatting the amount (card %s)",
  async (isCard) => {
    const action = isCard ? "/card-payment" : "/pay";
    let tries = 0;
    const { calls } = show({
      obligations: [
        obligation(internetId, "Internet", "45.50", {
          cardAccountId: isCard ? card : null,
        }),
      ],
      occurrences: [occurrence(occToday, internetId, today, "45.50")],
      write: ({ path }) => {
        if (path.endsWith(action) && ++tries === 1)
          return failure(503, "TRANSIENT_CONFLICT");
      },
    });
    async function open() {
      fireEvent.click(
        await screen.findByRole("button", { name: "Pay · Internet" }),
      );
      return within(
        await screen.findByRole("dialog", { name: "Pay · Internet" }),
      );
    }
    const first = await open();
    fireEvent.change(first.getByLabelText("Amount (USD)"), {
      target: { value: "45.5" },
    });
    fireEvent.click(first.getByRole("button", { name: "Pay" }));
    await first.findByRole("button", { name: "Try again" });
    fireEvent.click(first.getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    const retry = await open();
    fireEvent.click(retry.getByRole("button", { name: "Pay" }));
    await screen.findByText("Payment recorded.");
    const sent = calls.filter(({ path }) => path.endsWith(action));
    expect(sent).toHaveLength(2);
    expect(sent[0]?.key).toBeTruthy();
    expect(sent[1]).toEqual(sent[0]);
  },
);

it("rejects an incomplete obligation detail without enabling an expense", async () => {
  const { calls } = show({
    read: ({ path }) =>
      path === base + "/obligations/" + internetId
        ? Response.json({ id: internetId, name: "Internet" })
        : undefined,
  });
  fireEvent.click(
    await screen.findByRole("button", { name: "Pay · Internet" }),
  );
  await screen.findByText("We couldn't verify the payment type. Try again.");
  expect(screen.queryByRole("button", { name: "Pay" })).toBeNull();
  expect(calls.some(({ method }) => method === "POST")).toBe(false);
});

it("explains a payment type change after opening the form", async () => {
  show({
    write: ({ path }) =>
      path.endsWith("/pay")
        ? failure(422, "OBLIGATION_PAYMENT_TYPE_MISMATCH")
        : undefined,
  });
  fireEvent.click(
    await screen.findByRole("button", { name: "Pay · Internet" }),
  );
  const dialog = within(
    await screen.findByRole("dialog", { name: "Pay · Internet" }),
  );
  fireEvent.click(dialog.getByRole("button", { name: "Pay" }));
  expect(
    await dialog.findByText(
      "The payment type changed. Close this dialog and reopen the payment.",
    ),
  ).toBeVisible();
});

it("clears a selection hidden by the search and refuses to submit it", async () => {
  const { calls } = show();
  fireEvent.click(
    await screen.findByRole("button", { name: "Link movement · Internet" }),
  );
  const dialog = within(
    await screen.findByRole("dialog", { name: "Link movement · Internet" }),
  );
  fireEvent.click(await dialog.findByRole("button", { name: /Supermarket/ }));
  const search = dialog.getByLabelText("Search movements");
  fireEvent.change(search, { target: { value: "unmatched" } });
  fireEvent.click(dialog.getByRole("button", { name: "Link movement" }));
  expect(await dialog.findByText("Select a movement.")).toBeVisible();
  expect(calls.some(({ path }) => path.endsWith("/link"))).toBe(false);
  fireEvent.change(search, { target: { value: "" } });
  expect(dialog.getByRole("button", { name: /Supermarket/ })).toHaveAttribute(
    "aria-pressed",
    "false",
  );
});

it("keeps pagination when the loaded movements do not match the search", async () => {
  show({
    read: ({ path, query }) => {
      if (path === base + "/transactions")
        return Response.json(
          query.cursor
            ? {
                transactions: [movement("second", "EXPENSE", "1.00", "Bakery")],
                nextCursor: null,
              }
            : {
                transactions: [movement("first", "EXPENSE", "2.00", "Store")],
                nextCursor: "more",
              },
        );
    },
  });
  fireEvent.click(
    await screen.findByRole("button", { name: "Link movement · Internet" }),
  );
  const dialog = within(
    await screen.findByRole("dialog", { name: "Link movement · Internet" }),
  );
  await dialog.findByText("Store");
  fireEvent.change(dialog.getByLabelText("Search movements"), {
    target: { value: "bakery" },
  });
  fireEvent.click(dialog.getByRole("button", { name: "Load more" }));
  expect(await dialog.findByText("Bakery")).toBeVisible();
});

it.each(["CARD_PAYMENT", "LOAN_PAYMENT"] as const)(
  "resolves the obligation by ID and limits %s to its destination",
  async (type) => {
    const { calls } = show({
      read: ({ path }) =>
        path === base + "/obligations/" + internetId
          ? Response.json(
              obligation(
                internetId,
                "Internet",
                "45.50",
                type === "CARD_PAYMENT"
                  ? { cardAccountId: card }
                  : { loanAccountId: card },
              ),
            )
          : undefined,
      transactions: [
        movement("wrong", "EXPENSE", "1.00", "Purchase"),
        movement("other", type, "2.00", "Other", { counterAccountId: wallet }),
        movement("right", type, "3.00", "Correct", { counterAccountId: card }),
      ],
      write: ({ path }) =>
        path.endsWith("/link")
          ? failure(422, "OBLIGATION_PAYMENT_TYPE_MISMATCH")
          : undefined,
    });
    fireEvent.click(
      await screen.findByRole("button", { name: "Link movement · Internet" }),
    );
    const dialog = within(
      await screen.findByRole("dialog", { name: "Link movement · Internet" }),
    );
    fireEvent.click(await dialog.findByRole("button", { name: /Correct/ }));
    expect(dialog.queryByText("Purchase")).not.toBeInTheDocument();
    expect(dialog.queryByText("Other")).not.toBeInTheDocument();
    expect(
      calls.some(
        ({ path, query }) =>
          path === base + "/transactions" &&
          query.type === type &&
          query.accountId === card,
      ),
    ).toBe(true);
    fireEvent.click(dialog.getByRole("button", { name: "Link movement" }));
    expect(
      await dialog.findByText(
        "This movement does not match the payment type or destination account.",
      ),
    ).toBeVisible();
  },
);

it("skips hidden summaries, reuses fresh totals on return and refetches after invalidation", async () => {
  const { calls, router } = show({ path: "/app/payments?tab=obligations" });
  const summaries = () => calls.filter((call) => call.path === summaryPath);
  await screen.findByRole("button", { name: "New obligation" });
  expect(summaries()).toHaveLength(0);
  const switchTab = (tab?: "obligations") =>
    act(() =>
      router.navigate({
        to: "/app/payments",
        search: {
          tab,
          status: undefined,
          showClosed: undefined,
          from: undefined,
          to: undefined,
        },
      }),
    );
  await switchTab();
  await screen.findByText("$975.50");
  expect(summaries()).toHaveLength(1);
  await switchTab("obligations");
  await screen.findByRole("button", { name: "New obligation" });
  await switchTab();
  await screen.findByText("$975.50");
  expect(summaries()).toHaveLength(1);
  await act(() =>
    router.options.context.queryClient.invalidateQueries({
      queryKey: ["finance", spaceId, "occurrences"],
    }),
  );
  expect(summaries()).toHaveLength(2);
});
