import { setTestFetch } from "../movement-form/test-request";
import type { ApiSchemas } from "@amuniva/api-client";
import { focusManager } from "@tanstack/react-query";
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
    loanAccountId: null,
    cardAccountId: null,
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
    loanAccountId: null,
    cardAccountId: null,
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
      cardInstallmentsDue: null,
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
      cardInstallmentsDue: null,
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
      cardInstallmentsDue: null,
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

async function show(
  options: {
    reminders?: ApiSchemas["Reminder"][];
    remindersEnabled?: boolean;
    loanAccountId?: string;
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
        case "/api/v1/auth/session":
          return Response.json({ userId: "owner" });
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
        case base + "/obligations/" + rentId:
          return Response.json({
            ...obligations[0],
            loanAccountId: options.loanAccountId ?? null,
          });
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
                available: "500.00",
                earmarked: "0.00",
                earmarksOverdrawn: false,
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
    if (call.method === "POST" && call.path.startsWith(base + "/reminders/")) {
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
  await renderRoute(router);
  return { calls, state, router };
}

beforeEach(() => {
  localStorage.clear();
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
        this.dispatchEvent(new Event("close"));
      },
    },
  });
});

afterEach(() => vi.restoreAllMocks());

it("persists navigation groups and the desktop rail across mounts", async () => {
  await show();
  const nav = await screen.findByRole("navigation", {
    name: "Main navigation",
  });
  const money = within(nav).getByRole("button", { name: "Money" });
  const planning = within(nav).getByRole("button", { name: "Planning" });
  expect(money).toHaveAttribute("aria-expanded", "true");
  expect(planning).toHaveAttribute("aria-expanded", "true");
  expect(within(nav).getByRole("link", { name: "Accounts" })).toHaveAttribute(
    "aria-current",
    "page",
  );
  fireEvent.click(money);
  expect(money).toHaveAttribute("aria-expanded", "false");
  expect(
    within(nav).queryByRole("link", { name: "Accounts" }),
  ).not.toBeInTheDocument();
  fireEvent.click(planning);
  expect(planning).toHaveAttribute("aria-expanded", "false");
  fireEvent.click(screen.getByRole("button", { name: "Collapse sidebar" }));
  expect(
    screen.getByRole("button", { name: "Expand sidebar" }),
  ).toHaveAttribute("aria-expanded", "false");
  expect(within(nav).getByRole("link", { name: "Accounts" })).toBeVisible();

  cleanup();
  await show();
  fireEvent.click(
    await screen.findByRole("button", { name: "Expand sidebar" }),
  );
  expect(
    screen.getByRole("button", { name: "Collapse sidebar" }),
  ).toHaveAttribute("aria-expanded", "true");
  expect(screen.getByRole("button", { name: "Money" })).toHaveAttribute(
    "aria-expanded",
    "false",
  );
  expect(screen.getByRole("button", { name: "Planning" })).toHaveAttribute(
    "aria-expanded",
    "false",
  );
});

it("uses the native mobile drawer, restores focus on Escape and closes when navigating", async () => {
  vi.stubGlobal(
    "matchMedia",
    vi.fn((query: string) => ({
      matches: query === "(width < 768px)",
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    })),
  );
  const { router } = await show();
  const trigger = await screen.findByRole("button", {
    name: "Open navigation",
  });
  expect(trigger).toHaveAttribute("aria-expanded", "false");
  fireEvent.click(trigger);
  const drawer = screen.getByRole("dialog", { name: "Main navigation" });
  expect(drawer).toHaveAttribute("open");
  expect(trigger).toHaveAttribute("aria-expanded", "true");
  expect(
    within(drawer).getByRole("button", { name: "Close navigation" }),
  ).toHaveFocus();
  fireEvent(drawer, new Event("cancel", { cancelable: true }));
  expect(drawer).not.toHaveAttribute("open");
  expect(trigger).toHaveAttribute("aria-expanded", "false");
  expect(trigger).toHaveFocus();

  fireEvent.click(trigger);
  expect(
    within(drawer).queryByLabelText(/Account menu/),
  ).not.toBeInTheDocument();
  fireEvent.click(within(drawer).getByRole("link", { name: "Activity" }));
  await waitFor(() =>
    expect(router.state.location.pathname).toBe("/app/activity"),
  );
  expect(drawer).not.toHaveAttribute("open");
  const avatar = screen.getByRole("button", { name: /Account menu/ });
  expect(trigger.closest("header")).toContainElement(avatar);
  fireEvent.click(avatar);
  fireEvent.click(
    screen.getByRole("menuitem", { name: "Profile and preferences" }),
  );
  await waitFor(() =>
    expect(router.state.location.pathname).toBe("/app/settings/profile"),
  );
  expect(drawer).not.toHaveAttribute("open");
  expect(trigger).toHaveAttribute("aria-expanded", "false");
  expect(await screen.findByRole("heading", { name: "Profile" })).toBeVisible();
});

it("shares the count with the bell and only signals overdue payments when present", async () => {
  const { calls } = await show({ pageSize: 1 });
  const link = await screen.findByRole("link", {
    name: "Payments 2 pending payments Some payments are overdue",
  });
  expect(within(link).getByText("2")).toBeVisible();
  expect(link.querySelector(".sidebar-overdue")).toBeVisible();
  expect(calls.filter(({ path }) => path === base + "/reminders")).toHaveLength(
    1,
  );

  fireEvent.click(screen.getByRole("button", { name: "Reminders, 2 pending" }));
  fireEvent.click(await screen.findByRole("button", { name: "Got it · Rent" }));
  const upcoming = await screen.findByRole("link", {
    name: "Payments 1 pending payment",
  });
  expect(upcoming.querySelector(".sidebar-overdue")).toBeNull();
});

it("hides a cached badge when the user disables reminders", async () => {
  await show();
  await screen.findByRole("link", { name: /Payments 2 pending/ });
  fireEvent.click(screen.getByRole("button", { name: "Reminders, 2 pending" }));
  const dialog = screen.getByRole("dialog", { name: "Reminders" });
  fireEvent.click(
    within(dialog).getByRole("button", { name: /disable reminders/i }),
  );
  const link = await screen.findByRole("link", { name: "Payments" });
  expect(link.querySelector(".sidebar-count")).toBeNull();
  expect(link.querySelector(".sidebar-overdue")).toBeNull();
});

it("places one bell in the contextual header across authenticated routes", async () => {
  const { router, calls } = await show();
  await screen.findByRole("button", { name: "Reminders, 2 pending" });
  for (const to of [
    "/app",
    "/app/activity",
    "/app/accounts",
    "/app/budgets",
    "/app/payments",
    "/app/movements/new",
    "/app/settings/profile",
  ] as const) {
    await act(() => router.navigate({ to }));
    const bell = await screen.findByRole("button", {
      name: "Reminders, 2 pending",
    });
    expect(bell.closest(".page-header")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: /^Reminders/ })).toHaveLength(
      1,
    );
  }
  expect(calls.filter(({ path }) => path === base + "/reminders")).toHaveLength(
    1,
  );
});

it("shows an accessible bell badge, reminders with relative dates, and dismisses and snoozes", async () => {
  const { calls } = await show();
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
  expect(
    await within(dialog).findByText("Reminder dismissed."),
  ).toBeInTheDocument();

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
  expect(
    within(dialog).getByRole("link", { name: "View all payments" }),
  ).toHaveAttribute("href", "/app/payments");
});

it("returns focus to the bell when closing with Escape", async () => {
  await show();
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
  const empty = await show({ reminders: [] });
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
  const failing = await show({ failReminders: true });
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
  const notice = await screen.findByText("Payment recorded.");
  expect(notice).toHaveAttribute("role", "status");
  expect(notice.closest("dialog")).toBeNull();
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

it("manages reminders from profile through the same dialog without submitting the draft", async () => {
  const { calls, router } = await show();
  await screen.findByRole("button", { name: "Reminders, 2 pending" });
  await act(() => router.navigate({ to: "/app/settings/profile" }));
  const name = await screen.findByRole("textbox", { name: "Display name" });
  fireEvent.change(name, { target: { value: "Draft" } });
  const manage = screen.getByRole("button", { name: "Manage reminders" });
  manage.focus();
  fireEvent.click(manage);
  const dialog = await screen.findByRole("dialog", { name: "Reminders" });
  expect(calls.filter((c) => c.path === base + "/reminders")).toHaveLength(1);
  fireEvent.click(
    within(dialog).getByRole("button", { name: "Disable reminders" }),
  );
  await within(dialog).findByRole("button", { name: "Enable reminders" });
  fireEvent.click(within(dialog).getByRole("button", { name: "Close" }));
  await waitFor(() => expect(dialog).not.toBeInTheDocument());
  expect(screen.getByText("Disabled")).toBeVisible();
  expect(name).toHaveValue("Draft");
  expect(screen.getByRole("button", { name: "Save changes" })).toBeEnabled();
  expect(calls.filter((c) => c.method === "PATCH").map((c) => c.body)).toEqual([
    { remindersEnabled: false },
  ]);
});

it("toggles the global preference from the popover", async () => {
  const { calls } = await show();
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
  const { calls } = await show({ reminders: manyReminders(), pageSize: 2 });
  const bell = await screen.findByRole("button", {
    name: "Reminders, 3 pending",
  });
  fireEvent.click(bell);
  const dialog = screen.getByRole("dialog", { name: "Reminders" });
  expect(await within(dialog).findByText("Rent")).toBeVisible();
  expect(within(dialog).queryByText("Gym")).not.toBeInTheDocument();
  const loadMore = within(dialog).getByRole("button", { name: "Load more" });
  fireEvent.click(loadMore);
  const reminder = await within(dialog).findByText("Gym");
  expect(reminder).toBeVisible();
  expect(
    await within(dialog).findByText("Loaded 1 more reminders."),
  ).toBeInTheDocument();
  await waitFor(() => expect(reminder.closest("li")).toHaveFocus());
  expect(
    within(dialog).queryByRole("button", { name: "Load more" }),
  ).not.toBeInTheDocument();
  expect(
    calls.some(
      (call) => call.path === base + "/reminders" && call.query.cursor === "2",
    ),
  ).toBe(true);
  const close = within(dialog).getByRole("button", { name: "Close" });
  expect(close).toHaveTextContent(/^$/);
  expect(within(dialog).queryByRole("button", { name: "Cancel" })).toBeNull();
  fireEvent.click(close);
  expect(
    screen.queryByText("Loaded 1 more reminders."),
  ).not.toBeInTheDocument();
});

it("resets the infinite query when a manual load-more cursor is rejected", async () => {
  const view = await show({ reminders: manyReminders(), pageSize: 2 });
  const bell = await screen.findByRole("button", {
    name: "Reminders, 3 pending",
  });
  fireEvent.click(bell);
  const dialog = screen.getByRole("dialog", { name: "Reminders" });
  expect(await within(dialog).findByText("Rent")).toBeVisible();
  view.state.rejectCursor = true;
  fireEvent.click(within(dialog).getByRole("button", { name: "Load more" }));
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
    const view = await show({ reminders: manyReminders(), pageSize: 2 });
    const bell = await screen.findByRole("button", {
      name: "Reminders, 3 pending",
    });
    fireEvent.click(bell);
    const dialog = screen.getByRole("dialog", { name: "Reminders" });
    expect(await within(dialog).findByText("Rent")).toBeVisible();
    fireEvent.click(within(dialog).getByRole("button", { name: "Load more" }));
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

it("masks reminder amounts in the bell without exposing the original in the DOM", async () => {
  await show();
  fireEvent.click(await screen.findByRole("button", { name: "Hide amounts" }));
  fireEvent.click(
    await screen.findByRole("button", { name: "Reminders, 2 pending" }),
  );
  const dialog = screen.getByRole("dialog", { name: "Reminders" });
  expect(within(dialog).getAllByText("$••••")[0]).toHaveAttribute(
    "aria-hidden",
    "true",
  );
  expect(within(dialog).getAllByText("Amount hidden")[0]).toHaveClass(
    "visually-hidden",
  );
  expect(dialog.outerHTML).not.toContain("900.00");
});

it("uses the loan detail instead of the ordinary obligation in the reminder list", async () => {
  const { calls } = await show({ loanAccountId: "loan" });
  fireEvent.click(
    await screen.findByRole("button", { name: "Reminders, 2 pending" }),
  );
  fireEvent.click(await screen.findByRole("button", { name: "Pay · Rent" }));
  expect(await screen.findByLabelText("Principal")).toBeVisible();
  expect(calls.some(({ path }) => path.endsWith("/pay"))).toBe(false);
});
