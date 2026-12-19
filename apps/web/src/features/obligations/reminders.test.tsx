import { setTestFetch } from "../movement-form/test-request";
import type { ApiSchemas } from "@amuniva/api-client";
import { focusManager } from "@tanstack/react-query";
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
import { makeRouter } from "../../router";

const spaceId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a0";
const wallet = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a1";
const food = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a2";
const rentId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6b1";
const internetId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6b2";
const occRent = "0193d88a-9e4b-7ade-9856-a9c7ba23e6c1";
const occInternet = "0193d88a-9e4b-7ade-9856-a9c7ba23e6c2";
const base = `/api/v1/spaces/${spaceId}`;

const obligations: ApiSchemas["Obligation"][] = [
  {
    id: rentId,
    name: "Rent",
    currency: "USD",
    expectedAmount: "900.00",
    categoryId: food,
    suggestedAccountId: wallet,
    recurrence: { frequency: "MONTHLY", interval: 1, dayOfMonth: 1 },
    startDate: "2026-01-01",
    endDate: null,
    status: "ACTIVE",
    reminderEnabled: true,
    reminderDays: 3,
    createdAt: "2026-01-01T00:00:00Z",
    updatedAt: "2026-01-01T00:00:00Z",
  },
  {
    id: internetId,
    name: "Internet",
    currency: "USD",
    expectedAmount: "45.50",
    categoryId: food,
    suggestedAccountId: wallet,
    recurrence: { frequency: "MONTHLY", interval: 1, dayOfMonth: 10 },
    startDate: "2026-01-01",
    endDate: null,
    status: "ACTIVE",
    reminderEnabled: true,
    reminderDays: 2,
    createdAt: "2026-01-01T00:00:00Z",
    updatedAt: "2026-01-01T00:00:00Z",
  },
];

function reminders(): ApiSchemas["Reminder"][] {
  return [
    {
      occurrenceId: occRent,
      obligationId: rentId,
      obligationName: "Rent",
      dueDate: "2026-12-16",
      expectedAmount: "900.00",
      currency: "USD",
      overdue: true,
      daysUntilDue: -2,
    },
    {
      occurrenceId: occInternet,
      obligationId: internetId,
      obligationName: "Internet",
      dueDate: "2026-12-19",
      expectedAmount: "45.50",
      currency: "USD",
      overdue: false,
      daysUntilDue: 1,
    },
  ];
}

function manyReminders(): ApiSchemas["Reminder"][] {
  return [
    ...reminders(),
    {
      occurrenceId: "0193d88a-9e4b-7ade-9856-a9c7ba23e6c3",
      obligationId: rentId,
      obligationName: "Gym",
      dueDate: "2026-12-20",
      expectedAmount: "30.00",
      currency: "USD",
      overdue: false,
      daysUntilDue: 2,
    },
  ];
}

type Call = {
  method: string;
  path: string;
  query: Record<string, string>;
  body: unknown;
};

function failure(status: number, code: string, fields: string[] = []) {
  return Response.json(
    {
      error: {
        code,
        details: { fields },
        requestId: "test",
        message: "PRIVATE RAW ERROR",
      },
    },
    { status },
  );
}

function show(
  options: {
    reminders?: ApiSchemas["Reminder"][];
    remindersEnabled?: boolean;
    failReminders?: boolean;
    pageSize?: number;
    rejectCursor?: boolean;
  } = {},
) {
  const state = {
    reminders: options.reminders ?? reminders(),
    remindersEnabled: options.remindersEnabled ?? true,
    failReminders: options.failReminders ?? false,
    rejectCursor: options.rejectCursor ?? false,
    fresh: false,
  };
  const pageSize = options.pageSize ?? Math.max(1, state.reminders.length);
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
        request.method === "GET"
          ? undefined
          : request.body
            ? await request.json()
            : undefined,
    };
    calls.push(call);
    if (call.method === "GET") {
      switch (call.path) {
        case "/api/v1/me/profile":
          return Response.json({
            email: "test@example.test",
            displayName: null,
            preferredLocale: "en",
            timeZone: "America/El_Salvador",
            remindersEnabled: state.remindersEnabled,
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
        case base + "/reminders": {
          if (state.failReminders) return failure(503, "AUTH_UNAVAILABLE");
          if (!state.remindersEnabled) {
            return Response.json({
              reminders: [],
              count: 0,
              nextCursor: null,
            });
          }
          if (call.query.cursor && state.rejectCursor) {
            state.fresh = true;
            return failure(400, "VALIDATION_FAILED", ["cursor"]);
          }
          if (state.fresh) {
            return Response.json({
              reminders: [
                {
                  occurrenceId: "0193d88a-9e4b-7ade-9856-a9c7ba23e6ff",
                  obligationId: rentId,
                  obligationName: "Fresh",
                  dueDate: "2026-12-20",
                  expectedAmount: "30.00",
                  currency: "USD",
                  overdue: false,
                  daysUntilDue: 2,
                },
              ],
              count: 1,
              nextCursor: null,
            });
          }
          const offset = Number(call.query.cursor ?? 0);
          const page = state.reminders.slice(offset, offset + pageSize);
          const nextOffset = offset + page.length;
          return Response.json({
            reminders: page,
            count: state.reminders.length,
            nextCursor:
              nextOffset < state.reminders.length ? String(nextOffset) : null,
          });
        }
        case base + "/obligations":
          return Response.json({ obligations, nextCursor: null });
        case base + "/accounts":
          return Response.json({
            accounts: [
              {
                id: wallet,
                name: "Wallet",
                type: "CASH",
                class: "ASSET",
                status: "ACTIVE",
                balance: "500.00",
                openingBalanceEditable: false,
                currency: "USD",
                includeInOverview: true,
                creditCard: null,
                createdAt: "2026-01-01T00:00:00Z",
              },
            ],
          });
        case base + "/categories":
          return Response.json({
            categories: [
              { id: food, name: "Food", kind: "EXPENSE", active: true },
            ],
          });
      }
    }
    if (call.method === "PATCH" && call.path === "/api/v1/me/profile") {
      const body = call.body as { remindersEnabled: boolean };
      state.remindersEnabled = body.remindersEnabled;
      return Response.json({
        email: "test@example.test",
        displayName: null,
        preferredLocale: "en",
        timeZone: "America/El_Salvador",
        remindersEnabled: state.remindersEnabled,
        emailVerified: true,
      });
    }
    if (
      call.method === "POST" &&
      call.path.startsWith(base + "/reminders/")
    ) {
      const rest = call.path.slice((base + "/reminders/").length);
      const [id] = rest.split("/");
      state.reminders = state.reminders.filter(
        (item) => item.occurrenceId !== id,
      );
      return new Response(null, { status: 204 });
    }
    if (
      call.method === "POST" &&
      call.path.startsWith(base + "/obligation-occurrences/") &&
      call.path.endsWith("/pay")
    ) {
      const id = call.path
        .slice((base + "/obligation-occurrences/").length)
        .split("/")[0];
      state.reminders = state.reminders.filter(
        (item) => item.occurrenceId !== id,
      );
      return new Response(null, { status: 204 });
    }
    throw new Error(`Unexpected request ${call.method} ${call.path}`);
  });
  const router = makeRouter(
    "en",
    createMemoryHistory({ initialEntries: ["/app/accounts"] }),
  );
  render(<RouterProvider router={router} />);
  return { calls, state, router };
}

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

afterEach(() => vi.restoreAllMocks());

it("shows an accessible bell badge, reminders with relative dates, and dismisses and snoozes", async () => {
  const { calls } = show();
  const bell = await screen.findByRole("button", {
    name: "Reminders, 2 pending",
  });
  expect(within(bell).getByText("2")).toBeInTheDocument();
  bell.focus();
  fireEvent.click(bell);
  const dialog = screen.getByRole("dialog", { name: "Reminders" });
  expect(within(dialog).getByText("Rent")).toBeVisible();
  expect(within(dialog).getByText("Overdue by 2 days")).toBeVisible();
  expect(within(dialog).getByText("$900.00")).toBeVisible();
  expect(within(dialog).getByText("Due tomorrow")).toBeVisible();
  expect(
    within(dialog).queryByRole("button", { name: "Snooze · Rent" }),
  ).not.toBeInTheDocument();

  fireEvent.click(
    within(dialog).getByRole("button", { name: "Got it · Rent" }),
  );
  await waitFor(() =>
    expect(within(dialog).queryByText("Rent")).not.toBeInTheDocument(),
  );
  expect(
    calls.find(
      (call) =>
        call.method === "POST" &&
        call.path === `${base}/reminders/${occRent}/dismiss`,
    ),
  ).toBeDefined();
  expect(
    screen.getByRole("button", { name: "Reminders, 1 pending" }),
  ).toBeVisible();
  expect(await screen.findByText("Reminder dismissed.")).toBeInTheDocument();

  fireEvent.click(
    within(dialog).getByRole("button", { name: "Snooze · Internet" }),
  );
  expect(
    await within(dialog).findByText("You have no pending reminders."),
  ).toBeVisible();
  expect(
    calls.find(
      (call) =>
        call.method === "POST" &&
        call.path === `${base}/reminders/${occInternet}/snooze`,
    )?.body,
  ).toEqual({ days: 1 });
  expect(
    screen.getByRole("button", { name: "Reminders, none pending" }),
  ).toBeVisible();
  expect(within(dialog).getByRole("link", { name: "View all payments" })).toHaveAttribute(
    "href",
    "/app/payments",
  );
});

it("returns focus to the bell when closing with Escape", async () => {
  show();
  const bell = await screen.findByRole("button", {
    name: "Reminders, 2 pending",
  });
  bell.focus();
  fireEvent.click(bell);
  const dialog = screen.getByRole("dialog", { name: "Reminders" });
  await waitFor(() =>
    expect(
      within(dialog).getByRole("heading", { name: "Reminders" }),
    ).toHaveFocus(),
  );
  fireEvent(dialog, new Event("cancel", { cancelable: true }));
  await waitFor(() =>
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
  );
  expect(bell).toHaveFocus();
});

it("shows the empty state when there are no reminders", async () => {
  const empty = show({ reminders: [] });
  const bell = await screen.findByRole("button", {
    name: "Reminders, none pending",
  });
  fireEvent.click(bell);
  expect(
    await screen.findByText("You have no pending reminders."),
  ).toBeVisible();
  expect(
    screen.getByText("We'll let you know here when a due date approaches."),
  ).toBeVisible();
  expect(empty.calls.length).toBeGreaterThan(0);
});

it("recovers from a load error and pays from a reminder", async () => {
  const failing = show({ failReminders: true });
  const failedBell = await screen.findByRole("button", {
    name: "Reminders, none pending",
  });
  fireEvent.click(failedBell);
  expect(
    await screen.findByText("We couldn't load reminders. Try again."),
  ).toBeVisible();
  failing.state.failReminders = false;
  fireEvent.click(screen.getByRole("button", { name: "Try again" }));
  expect(await screen.findByText("Rent")).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Pay · Rent" }));
  expect(await screen.findByLabelText("Account")).toHaveValue(wallet);
  const payDialog = within(
    await screen.findByRole("dialog", { name: "Pay · Rent" }),
  );
  expect(payDialog.getByLabelText("Amount (USD)")).toHaveValue("900.00");
  fireEvent.click(payDialog.getByRole("button", { name: "Pay" }));
  expect(await screen.findByText("Payment recorded.")).toBeVisible();
  await waitFor(() =>
    expect(
      screen.getByRole("button", { name: "Reminders, 1 pending" }),
    ).toBeVisible(),
  );
  expect(
    failing.calls.find(
      (call) =>
        call.method === "POST" &&
        call.path === `${base}/obligation-occurrences/${occRent}/pay`,
    ),
  ).toBeDefined();
});

it("toggles the global preference from the popover", async () => {
  const { calls } = show();
  const bell = await screen.findByRole("button", {
    name: "Reminders, 2 pending",
  });
  fireEvent.click(bell);
  fireEvent.click(
    await screen.findByRole("button", { name: "Disable reminders" }),
  );
  expect(
    await screen.findByRole("button", { name: "Reminders disabled" }),
  ).toBeVisible();
  expect(
    calls.find(
      (call) => call.method === "PATCH" && call.path === "/api/v1/me/profile",
    )?.body,
  ).toEqual({ remindersEnabled: false });
  expect(
    screen.getByText(
      "Reminders are disabled. You won't see due-date alerts in the bell.",
    ),
  ).toBeVisible();
  expect(
    screen.queryByRole("button", { name: /Reminders, .* pending/ }),
  ).not.toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: "Enable reminders" }));
  expect(
    await screen.findByRole("button", { name: "Reminders, 2 pending" }),
  ).toBeVisible();
  expect(await screen.findByText("Rent")).toBeVisible();
});


it("loads more reminders with an accessible announcement and focus", async () => {
  const { calls } = show({ reminders: manyReminders(), pageSize: 2 });
  const bell = await screen.findByRole("button", {
    name: "Reminders, 3 pending",
  });
  fireEvent.click(bell);
  const dialog = screen.getByRole("dialog", { name: "Reminders" });
  expect(await within(dialog).findByText("Rent")).toBeVisible();
  expect(within(dialog).queryByText("Gym")).not.toBeInTheDocument();
  const loadMore = within(dialog).getByRole("button", { name: "Load more" });
  fireEvent.click(loadMore);
  expect(await within(dialog).findByText("Gym")).toBeVisible();
  expect(
    await screen.findByText("Loaded 1 more reminders."),
  ).toBeInTheDocument();
  expect(
    within(dialog).getByText("Gym").closest("li"),
  ).toHaveFocus();
  expect(
    within(dialog).queryByRole("button", { name: "Load more" }),
  ).not.toBeInTheDocument();
  expect(
    calls.some(
      (call) =>
        call.path === base + "/reminders" && call.query.cursor === "2",
    ),
  ).toBe(true);
  fireEvent.click(within(dialog).getByRole("button", { name: "Close" }));
  expect(
    screen.queryByText("Loaded 1 more reminders."),
  ).not.toBeInTheDocument();
});

it("resets the infinite query when a manual load-more cursor is rejected", async () => {
  const view = show({ reminders: manyReminders(), pageSize: 2 });
  const bell = await screen.findByRole("button", {
    name: "Reminders, 3 pending",
  });
  fireEvent.click(bell);
  const dialog = screen.getByRole("dialog", { name: "Reminders" });
  expect(await within(dialog).findByText("Rent")).toBeVisible();
  view.state.rejectCursor = true;
  fireEvent.click(
    within(dialog).getByRole("button", { name: "Load more" }),
  );
  expect(
    await screen.findByText(
      "The list was refreshed because the day changed. Try again.",
    ),
  ).toBeVisible();
  expect(await within(dialog).findByText("Fresh")).toBeVisible();
  expect(within(dialog).queryByText("Rent")).not.toBeInTheDocument();
  const reminderCalls = view.calls.filter(
    (call) => call.path === base + "/reminders",
  );
  expect(reminderCalls.at(-1)?.query.cursor).toBeUndefined();
});

it("resets the infinite query when an automatic refetch cursor is rejected", async () => {
  vi.useFakeTimers({ toFake: ["Date"] });
  try {
    vi.setSystemTime(new Date("2026-12-18T02:00:00Z"));
    const view = show({ reminders: manyReminders(), pageSize: 2 });
    const bell = await screen.findByRole("button", {
      name: "Reminders, 3 pending",
    });
    fireEvent.click(bell);
    const dialog = screen.getByRole("dialog", { name: "Reminders" });
    expect(await within(dialog).findByText("Rent")).toBeVisible();
    fireEvent.click(
      within(dialog).getByRole("button", { name: "Load more" }),
    );
    expect(await within(dialog).findByText("Gym")).toBeVisible();
    view.state.rejectCursor = true;
    vi.setSystemTime(new Date("2026-12-18T02:02:00Z"));
    act(() => {
      focusManager.setFocused(false);
      focusManager.setFocused(true);
    });
    expect(
      await screen.findByText(
        "The list was refreshed because the day changed. Try again.",
      ),
    ).toBeVisible();
    expect(await within(dialog).findByText("Fresh")).toBeVisible();
    expect(within(dialog).queryByText("Rent")).not.toBeInTheDocument();
    const reminderCalls = view.calls.filter(
      (call) => call.path === base + "/reminders",
    );
    expect(reminderCalls.at(-1)?.query.cursor).toBeUndefined();
  } finally {
    vi.useRealTimers();
    focusManager.setFocused(undefined);
  }
});
