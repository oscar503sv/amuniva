import { setTestFetch } from "../movement-form/test-request";
import { toApiError } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { createMemoryHistory, RouterProvider } from "@tanstack/react-router";
import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { beforeEach, describe, expect, it } from "vitest";
import { makeRouter } from "../../router";
import { todayInTimeZone } from "../movement-form/date";
import { availableActions } from "./expense-actions";
import { sharedExpenseError } from "./commands";

const householdId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a0";
const personalId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a1";
const alex = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a2";
const sam = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a3";
const expenseId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a4";
const accountId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a5";
const groceries = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a6";
const root = `/api/v1/spaces/${householdId}`;
const timeZone = "America/El_Salvador";

type Expense = ApiSchemas["HouseholdSharedExpense"];
type Write = {
  method: string;
  path: string;
  key: string | null;
  body: unknown;
};

function expense(overrides: Partial<Expense> = {}): Expense {
  return {
    allowedSettlementActions: ["VOID"],
    id: expenseId,
    description: "Weekly groceries",
    expenseDate: "2026-12-10",
    totalMinor: "10001",
    payerId: sam,
    payerName: "Sam",
    registeredById: sam,
    registeredByName: "Sam",
    splitMethod: "EQUAL",
    status: "CONFIRMED",
    allocations: [
      {
        userId: alex,
        displayName: "Alex",
        amountMinor: "5001",
        allowedSettlementActions: [],
        status: "PENDING",
      },
      {
        userId: sam,
        displayName: "Sam",
        amountMinor: "5000",
        allowedSettlementActions: [],
        status: "PAYER",
      },
    ],
    ...overrides,
  };
}

function failure(
  status: number,
  code: string,
  headers?: HeadersInit,
  fields: string[] = [],
) {
  return Response.json(
    {
      error: {
        code,
        details: fields.length ? { fields } : {},
        requestId: "test",
        message: "PRIVATE RAW ERROR",
      },
    },
    { status, headers },
  );
}

type Options = {
  path: string;
  role?: "ADMIN" | "MEMBER";
  expenses?: Expense[];
  inbox?: ApiSchemas["SharedExpenseInbox"]["items"];
  rule?: ApiSchemas["HouseholdDefaultSplitRule"];
  // Active accounts of the personal space; defaults to one bank account and
  // one receivable (not eligible to pay).
  accounts?: Record<string, string>[];
  respond?: (write: Write, attempt: number) => Response | undefined;
};

const reads: string[] = [];

function show(options: Options) {
  reads.length = 0;
  const role = options.role ?? "ADMIN";
  const expenses = options.expenses ?? [expense()];
  const writes: Write[] = [];
  const members: ApiSchemas["HouseholdMember"][] = [
    {
      id: alex,
      displayName: "Alex",
      role,
      joinedAt: "2026-12-01T00:00:00Z",
      isSelf: true,
    },
    {
      id: sam,
      displayName: "Sam",
      role: role === "ADMIN" ? "MEMBER" : "ADMIN",
      joinedAt: "2026-12-02T00:00:00Z",
      isSelf: false,
    },
  ];
  setTestFetch(async (input, init) => {
    const request =
      typeof input === "string" ? new Request(input, init) : (input as Request);
    const { pathname } = new URL(request.url);
    if (request.method === "GET") {
      reads.push(pathname);
      switch (pathname) {
        case "/api/v1/me/profile":
          return Response.json({
            email: "fixture@example.test",
            displayName: null,
            preferredLocale: "en",
            timeZone,
            remindersEnabled: true,
            emailVerified: true,
          });
        case "/api/v1/spaces":
          return Response.json([
            {
              id: personalId,
              kind: "PERSONAL",
              role: "OWNER",
              currencyCode: "USD",
              name: "Personal",
            },
            {
              id: householdId,
              kind: "HOUSEHOLD",
              role,
              currencyCode: "USD",
              name: "My home",
            },
          ]);
        case `/api/v1/spaces/${personalId}/reminders`:
          return Response.json({ reminders: [], count: 0, nextCursor: null });
        case `/api/v1/spaces/${personalId}/accounts`:
          return Response.json({
            accounts: options.accounts ?? [
              {
                id: accountId,
                name: "Checking",
                type: "BANK",
                status: "ACTIVE",
              },
              {
                id: "recv",
                name: "Owed to me",
                type: "RECEIVABLE",
                status: "ACTIVE",
              },
            ],
          });
        case `/api/v1/spaces/${personalId}/categories`:
          return Response.json({
            categories: [
              {
                id: groceries,
                kind: "EXPENSE",
                name: "Groceries",
                active: true,
              },
              { id: "old", kind: "EXPENSE", name: "Old", active: false },
            ],
          });
        case "/api/v1/household-invitations":
          return Response.json([]);
        case root + "/members":
          return Response.json(members);
        case root + "/invitations":
          return Response.json([]);
        case root + "/shared-expenses":
          return Response.json({ items: expenses, nextCursor: null });
        case root + "/shared-expenses/contributions":
          return Response.json([
            {
              userId: alex,
              displayName: "Alex",
              paidMinor: "20000",
              allocatedMinor: "12550",
              netMinor: "7450",
            },
            {
              userId: sam,
              displayName: "Sam",
              paidMinor: "0",
              allocatedMinor: "7450",
              netMinor: "-7450",
            },
          ]);
        case root + "/shared-expenses/default-split":
          return Response.json(
            options.rule ?? { splitMethod: "EQUAL", weights: [] },
          );
        case "/api/v1/me/shared-expense-inbox":
          return Response.json({
            items: options.inbox ?? [],
            nextCursor: null,
          });
      }
      const detail = expenses.find(
        ({ id }) => pathname === `${root}/shared-expenses/${id}`,
      );
      if (detail) return Response.json(detail);
      if (pathname.startsWith(root + "/shared-expenses/"))
        return failure(404, "NOT_FOUND");
    }
    const text = await request.text();
    const write: Write = {
      method: request.method,
      path: pathname,
      key: request.headers.get("Idempotency-Key"),
      body: text ? JSON.parse(text) : undefined,
    };
    writes.push(write);
    const override = options.respond?.(write, writes.length);
    if (override) return override;
    if (request.method === "PUT") return new Response(null, { status: 204 });
    if (request.method === "POST")
      return Response.json(
        { id: expenseId },
        { status: pathname.endsWith("/commands") ? 200 : 201 },
      );
    throw new Error(`Unexpected request ${request.method} ${pathname}`);
  });
  const router = makeRouter(
    "en",
    createMemoryHistory({ initialEntries: [options.path] }),
  );
  render(<RouterProvider router={router} />);
  return writes;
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

function addDays(date: string, days: number) {
  const value = new Date(`${date}T00:00:00Z`);
  value.setUTCDate(value.getUTCDate() + days);
  return value.toISOString().slice(0, 10);
}

async function openRegisterDialog() {
  const button = await screen.findByRole("button", { name: "Add expense" });
  await waitFor(() => expect(button).toBeEnabled());
  fireEvent.click(button);
  return within(await screen.findByRole("dialog", { name: "Add expense" }));
}

// The payer always pays from an own account: pick one and, while the payer's
// own share is positive, the private category that goes with it.
async function chooseFunding(
  dialog: ReturnType<typeof within>,
  { category = true }: { category?: boolean } = {},
) {
  fireEvent.change(
    await dialog.findByRole("combobox", { name: "Account or card" }),
    { target: { value: accountId } },
  );
  if (category)
    fireEvent.change(
      await dialog.findByRole("combobox", { name: "Your category" }),
      { target: { value: groceries } },
    );
}

function fill(
  dialog: ReturnType<typeof within>,
  values: { description?: string; amount?: string; date?: string },
) {
  if (values.description !== undefined)
    fireEvent.change(dialog.getByLabelText("Description"), {
      target: { value: values.description },
    });
  if (values.amount !== undefined)
    fireEvent.change(dialog.getByLabelText("Amount (USD)"), {
      target: { value: values.amount },
    });
  if (values.date !== undefined)
    fireEvent.change(dialog.getByLabelText("Date"), {
      target: { value: values.date },
    });
}

describe("registering a shared expense", () => {
  it("validates the future date and the split before sending anything", async () => {
    const writes = show({ path: "/app/household/expenses" });
    const dialog = await openRegisterDialog();
    const today = todayInTimeZone(timeZone);
    fill(dialog, {
      description: "Dinner",
      amount: "10.00",
      date: addDays(today, 2),
    });
    await chooseFunding(dialog);
    fireEvent.click(dialog.getByRole("radio", { name: "Percentages" }));
    fireEvent.change(dialog.getByLabelText("Alex’s percentage"), {
      target: { value: "60" },
    });
    fireEvent.click(dialog.getByRole("button", { name: "Add expense" }));

    expect(
      await dialog.findByText("The date can’t be later than today."),
    ).toBeVisible();
    expect(dialog.getByText("Percentages must add up to 100 %.")).toBeVisible();
    expect(writes).toHaveLength(0);

    fill(dialog, { date: today });
    fireEvent.change(dialog.getByLabelText("Alex’s percentage"), {
      target: { value: "60" },
    });
    fireEvent.change(dialog.getByLabelText("Sam’s percentage"), {
      target: { value: "40" },
    });
    fireEvent.click(dialog.getByRole("button", { name: "Add expense" }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0]).toEqual({
      method: "POST",
      path: root + "/shared-expenses",
      key: expect.any(String),
      body: {
        payerId: alex,
        description: "Dinner",
        expenseDate: today,
        totalMinor: "1000",
        splitMethod: "PERCENT",
        members: [
          { userId: alex, basisPoints: 6000 },
          { userId: sam, basisPoints: 4000 },
        ],
        accountId,
        categoryId: groceries,
      },
    });
  });

  it("requires amounts to add up to the total and previews each share", async () => {
    const writes = show({ path: "/app/household/expenses" });
    const dialog = await openRegisterDialog();
    fill(dialog, { description: "Rent", amount: "10.00" });
    await chooseFunding(dialog);
    fireEvent.click(dialog.getByRole("radio", { name: "Amounts" }));
    fireEvent.change(dialog.getByLabelText("Alex’s amount"), {
      target: { value: "4.00" },
    });
    fireEvent.change(dialog.getByLabelText("Sam’s amount"), {
      target: { value: "5.00" },
    });
    fireEvent.click(dialog.getByRole("button", { name: "Add expense" }));
    expect(
      await dialog.findByText("Amounts must add up to the expense total."),
    ).toBeVisible();
    expect(writes).toHaveLength(0);

    fireEvent.change(dialog.getByLabelText("Sam’s amount"), {
      target: { value: "6.00" },
    });
    expect(dialog.getByText("$6.00", { selector: "output" })).toBeVisible();
    fireEvent.click(dialog.getByRole("button", { name: "Add expense" }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect((writes[0]?.body as { members: unknown }).members).toEqual([
      { userId: alex, amountMinor: "400" },
      { userId: sam, amountMinor: "600" },
    ]);
  });

  it("preloads the household percent rule", async () => {
    show({
      path: "/app/household/expenses",
      rule: {
        splitMethod: "PERCENT",
        weights: [
          { userId: alex, basisPoints: 7000 },
          { userId: sam, basisPoints: 3000 },
        ],
      },
    });
    const dialog = await openRegisterDialog();
    expect(dialog.getByLabelText("Alex’s percentage")).toHaveValue("70");
    expect(dialog.getByLabelText("Sam’s percentage")).toHaveValue("30");
  });

  it("asks for a private account and category, then reuses the key on retry", async () => {
    const writes = show({
      path: "/app/household/expenses",
      respond: (_write, attempt) =>
        attempt === 1
          ? failure(503, "TRANSIENT_CONFLICT", { "Retry-After": "1" })
          : undefined,
    });
    const dialog = await openRegisterDialog();
    fill(dialog, { description: "Market", amount: "20.00" });
    expect(dialog.getByText("My space · Private")).toBeVisible();
    fireEvent.click(dialog.getByRole("button", { name: "Add expense" }));
    expect(
      await dialog.findByText("Choose the account or card you paid from."),
    ).toBeVisible();

    fireEvent.change(
      await dialog.findByRole("combobox", { name: "Account or card" }),
      {
        target: { value: accountId },
      },
    );
    expect(
      dialog.queryByRole("option", { name: "Owed to me" }),
    ).not.toBeInTheDocument();
    fireEvent.click(dialog.getByRole("button", { name: "Add expense" }));
    expect(
      await dialog.findByText("Choose a category for your share."),
    ).toBeVisible();
    expect(writes).toHaveLength(0);

    fireEvent.change(dialog.getByRole("combobox", { name: "Your category" }), {
      target: { value: groceries },
    });
    expect(
      dialog.queryByRole("option", { name: "Old" }),
    ).not.toBeInTheDocument();
    fireEvent.click(dialog.getByRole("button", { name: "Add expense" }));
    await waitFor(() => expect(writes).toHaveLength(1));
    const submit = dialog.getByRole("button", { name: "Add expense" });
    await waitFor(() => expect(submit).toBeEnabled(), { timeout: 2500 });
    fireEvent.click(submit);
    await waitFor(() => expect(writes).toHaveLength(2));
    expect(writes[0]?.key).toBeTruthy();
    expect(writes[1]).toEqual(writes[0]);
    expect(writes[0]?.body).toMatchObject({
      payerId: alex,
      accountId,
      categoryId: groceries,
    });
  });

  it("hides the funding choices when someone else paid", async () => {
    show({ path: "/app/household/expenses" });
    const dialog = await openRegisterDialog();
    expect(
      dialog.getByText("Payment account", { selector: "legend" }),
    ).toBeVisible();
    fireEvent.change(dialog.getByRole("combobox", { name: "Who paid?" }), {
      target: { value: sam },
    });
    expect(dialog.queryByText("Payment account")).not.toBeInTheDocument();
  });

  it("offers no external payment: an own account is the only way to pay", async () => {
    show({ path: "/app/household/expenses" });
    const dialog = await openRegisterDialog();
    expect(
      await dialog.findByRole("combobox", { name: "Account or card" }),
    ).toBeVisible();
    expect(dialog.queryByRole("radio", { name: /external/i })).toBeNull();
    expect(dialog.queryByText(/external payment/i)).toBeNull();
  });

  it("shows an accessible way to create an account and blocks sending when there is none", async () => {
    const writes = show({
      path: "/app/household/expenses",
      accounts: [
        {
          id: "recv",
          name: "Owed to me",
          type: "RECEIVABLE",
          status: "ACTIVE",
        },
      ],
    });
    const dialog = await openRegisterDialog();
    fill(dialog, { description: "Dinner", amount: "10.00" });
    expect(await dialog.findByText("You need an account to pay")).toBeVisible();
    const link = dialog.getByRole("link", { name: "Create an account" });
    expect(link).toHaveAttribute("href", "/app/accounts");
    expect(
      dialog.queryByRole("combobox", { name: "Account or card" }),
    ).toBeNull();
    const submit = dialog.getByRole("button", { name: "Add expense" });
    expect(submit).toBeDisabled();
    fireEvent.click(submit);
    expect(writes).toHaveLength(0);
  });

  it("lets someone else's payment be registered without an own account", async () => {
    const writes = show({
      path: "/app/household/expenses",
      accounts: [],
    });
    const dialog = await openRegisterDialog();
    fill(dialog, { description: "Dinner", amount: "10.00" });
    fireEvent.change(dialog.getByRole("combobox", { name: "Who paid?" }), {
      target: { value: sam },
    });
    expect(dialog.queryByText("You need an account to pay")).toBeNull();
    fireEvent.click(dialog.getByRole("button", { name: "Add expense" }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0]?.body).not.toHaveProperty("accountId");
    expect(writes[0]?.body).not.toHaveProperty("externalPayment");
  });
});

describe("available actions", () => {
  const base = expense();
  it.each([
    [
      "payer, waiting for confirmation",
      { status: "PENDING_PAYER", payerId: alex },
      ["CONFIRM_PAYER", "REJECT_PAYER", "VOID"],
    ],
    ["member, waiting for the payer", { status: "PENDING_PAYER" }, []],
    [
      "registrant who is not the payer, waiting for the payer",
      { status: "PENDING_PAYER", payerId: sam, registeredById: alex },
      ["VOID"],
    ],
    [
      "payer who did not register, waiting for confirmation",
      { status: "PENDING_PAYER", payerId: alex, registeredById: sam },
      ["CONFIRM_PAYER", "REJECT_PAYER", "VOID"],
    ],
    [
      "registrant of a confirmed expense paid by someone else",
      { status: "CONFIRMED", payerId: sam, registeredById: alex },
      ["ACCEPT", "REJECT"],
    ],
    ["participant with a pending share", {}, ["ACCEPT", "REJECT"]],
    ["payer of a confirmed expense", { payerId: alex }, ["VOID"]],
    [
      "payer of a disputed expense",
      { status: "DISPUTED", payerId: alex },
      ["VOID"],
    ],
    ["participant of a disputed expense", { status: "DISPUTED" }, []],
    [
      "participant asked to confirm the void",
      {
        status: "VOIDING",
        allocations: [
          {
            userId: alex,
            displayName: "Alex",
            amountMinor: "5001",
            allowedSettlementActions: [],
            status: "VOID_PENDING",
          },
          {
            userId: sam,
            displayName: "Sam",
            amountMinor: "5000",
            allowedSettlementActions: [],
            status: "PAYER",
          },
        ],
      },
      ["CONFIRM_VOID"],
    ],
    ["voided expense", { status: "VOIDED" }, []],
    ["rejected expense", { status: "REJECTED", payerId: alex }, []],
    [
      "participant who already accepted",
      {
        allocations: [
          {
            userId: alex,
            displayName: "Alex",
            amountMinor: "5001",
            allowedSettlementActions: [],
            status: "ACCEPTED",
          },
          {
            userId: sam,
            displayName: "Sam",
            amountMinor: "5000",
            allowedSettlementActions: [],
            status: "PAYER",
          },
        ],
      },
      [],
    ],
  ] as const)("%s", (_name, overrides, expected) => {
    expect(
      availableActions({ ...base, ...overrides } as Expense, alex),
    ).toEqual(expected);
  });

  it("offers nothing without a known actor", () => {
    expect(availableActions(base, undefined)).toEqual([]);
  });
});

describe("expense list and detail", () => {
  it("shows page not found when the shared expense detail returns 404", async () => {
    show({ path: `/app/household/expenses/${expenseId}`, expenses: [] });
    expect(
      await screen.findByRole("heading", { name: "Page not found" }),
    ).toBeVisible();
    expect(reads).toContain(`${root}/shared-expenses/${expenseId}`);
  });

  it("lists expenses with status chips and contributions as separate amounts", async () => {
    show({
      path: "/app/household/expenses",
      expenses: [
        expense(),
        expense({
          id: "0193d88a-9e4b-7ade-9856-a9c7ba23e6b0",
          description: "Old rent",
          status: "VOIDED",
        }),
      ],
    });
    expect(await screen.findByText("Weekly groceries")).toBeVisible();
    expect(screen.getByText("Confirmed")).toBeVisible();
    expect(screen.getByText("Voided")).toBeVisible();
    const contributions = within(
      await screen.findByRole("region", { name: "Contributions" }),
    );
    const alexCard = within(
      (await contributions.findByRole("heading", { name: "Alex" })).closest(
        "li",
      )!,
    );
    expect(alexCard.getByText("Paid").nextSibling).toHaveTextContent("$200.00");
    expect(alexCard.getByText("Allocated").nextSibling).toHaveTextContent(
      "$125.50",
    );
    expect(alexCard.getByText("Net").nextSibling).toHaveTextContent("+$74.50");
  });

  it("shows each part and offers accept/reject only for my pending share", async () => {
    show({ path: `/app/household/expenses/${expenseId}` });
    expect(
      await screen.findByRole("heading", {
        name: "Weekly groceries",
        level: 1,
      }),
    ).toBeVisible();
    expect(await screen.findByText("To answer")).toBeVisible();
    expect(
      screen.getByText("Paid", { selector: ".shared-chip" }),
    ).toBeVisible();
    expect(
      screen.getByRole("button", { name: "Accept my share" }),
    ).toBeVisible();
    expect(
      screen.getByRole("button", { name: "Reject my share" }),
    ).toBeVisible();
    expect(screen.queryByRole("button", { name: "Void expense" })).toBeNull();
  });

  it("explains when there is nothing to do and handles a missing expense", async () => {
    show({
      path: `/app/household/expenses/${expenseId}`,
      expenses: [expense({ status: "REJECTED" })],
    });
    expect(
      await screen.findByText("You have no pending actions on this expense."),
    ).toBeVisible();
  });

  it("shows not found for an expense outside the household", async () => {
    show({
      path: "/app/household/expenses/0193d88a-9e4b-7ade-9856-a9c7ba23e6ff",
    });
    expect(
      await screen.findByRole("heading", { name: "Page not found" }),
    ).toBeVisible();
  });

  it("accepts my share with a private category and a stable key", async () => {
    const writes = show({ path: `/app/household/expenses/${expenseId}` });
    fireEvent.click(
      await screen.findByRole("button", { name: "Accept my share" }),
    );
    const dialog = within(
      await screen.findByRole("dialog", { name: "Accept my share" }),
    );
    expect(await dialog.findByText("My space · Private")).toBeVisible();
    fireEvent.click(dialog.getByRole("button", { name: "Accept my share" }));
    expect(
      await dialog.findByText("Choose a category for your share."),
    ).toBeVisible();
    expect(writes).toHaveLength(0);
    fireEvent.change(dialog.getByRole("combobox", { name: "Your category" }), {
      target: { value: groceries },
    });
    fireEvent.click(dialog.getByRole("button", { name: "Accept my share" }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0]).toEqual({
      method: "POST",
      path: `${root}/shared-expenses/${expenseId}/commands`,
      key: expect.any(String),
      body: { action: "ACCEPT", categoryId: groceries },
    });
  });

  it("offers no external payment when confirming as payer", async () => {
    show({
      path: `/app/household/expenses/${expenseId}`,
      expenses: [expense({ status: "PENDING_PAYER", payerId: alex })],
    });
    fireEvent.click(
      await screen.findByRole("button", { name: "Confirm payment" }),
    );
    const dialog = within(
      await screen.findByRole("dialog", { name: "Confirm you paid" }),
    );
    expect(
      await dialog.findByRole("combobox", { name: "Account or card" }),
    ).toBeVisible();
    expect(dialog.getByText("My space · Private")).toBeVisible();
    expect(dialog.queryByRole("radio")).toBeNull();
    expect(dialog.queryByText(/external payment/i)).toBeNull();
  });

  it("requires an account to confirm as payer", async () => {
    const writes = show({
      path: `/app/household/expenses/${expenseId}`,
      expenses: [expense({ status: "PENDING_PAYER", payerId: alex })],
    });
    fireEvent.click(
      await screen.findByRole("button", { name: "Confirm payment" }),
    );
    const dialog = within(
      await screen.findByRole("dialog", { name: "Confirm you paid" }),
    );
    await dialog.findByRole("combobox", { name: "Account or card" });
    fireEvent.click(dialog.getByRole("button", { name: "Confirm payment" }));
    expect(
      await dialog.findByText("Choose the account or card you paid from."),
    ).toBeVisible();
    expect(writes).toHaveLength(0);
  });

  it("blocks confirming as payer and links to account creation when there is no eligible account", async () => {
    const writes = show({
      path: `/app/household/expenses/${expenseId}`,
      expenses: [expense({ status: "PENDING_PAYER", payerId: alex })],
      accounts: [],
    });
    fireEvent.click(
      await screen.findByRole("button", { name: "Confirm payment" }),
    );
    const dialog = within(
      await screen.findByRole("dialog", { name: "Confirm you paid" }),
    );
    expect(
      await dialog.findByRole("link", { name: "Create an account" }),
    ).toHaveAttribute("href", "/app/accounts");
    const submit = dialog.getByRole("button", { name: "Confirm payment" });
    expect(submit).toBeDisabled();
    fireEvent.click(submit);
    expect(writes).toHaveLength(0);
  });

  it("confirms as payer from an account, requiring a category for the own share", async () => {
    const writes = show({
      path: `/app/household/expenses/${expenseId}`,
      expenses: [expense({ status: "PENDING_PAYER", payerId: alex })],
    });
    fireEvent.click(
      await screen.findByRole("button", { name: "Confirm payment" }),
    );
    const dialog = within(
      await screen.findByRole("dialog", { name: "Confirm you paid" }),
    );
    fireEvent.change(
      await dialog.findByRole("combobox", { name: "Account or card" }),
      {
        target: { value: accountId },
      },
    );
    fireEvent.click(dialog.getByRole("button", { name: "Confirm payment" }));
    expect(
      await dialog.findByText("Choose a category for your share."),
    ).toBeVisible();
    fireEvent.change(dialog.getByRole("combobox", { name: "Your category" }), {
      target: { value: groceries },
    });
    fireEvent.click(dialog.getByRole("button", { name: "Confirm payment" }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0]?.body).toEqual({
      action: "CONFIRM_PAYER",
      accountId,
      categoryId: groceries,
    });
  });

  it.each([
    [
      "INSUFFICIENT_CASH",
      422,
      "That account doesn’t have enough cash for this payment.",
    ],
    [
      "FUNDING_ACCOUNT_ARCHIVED",
      409,
      "The funding account is archived. Reactivate it in My accounts and try again.",
    ],
    [
      "SHARED_EXPENSE_STATE_CONFLICT",
      409,
      "This action is no longer available because the expense changed. Check its status.",
    ],
  ])("shows a clear message for %s", async (code, status, message) => {
    const writes = show({
      path: `/app/household/expenses/${expenseId}`,
      expenses: [expense({ payerId: alex })],
      respond: () => failure(status, code),
    });
    fireEvent.click(
      await screen.findByRole("button", { name: "Void expense" }),
    );
    const dialog = within(
      await screen.findByRole("dialog", { name: "Void expense" }),
    );
    fireEvent.click(dialog.getByRole("button", { name: "Void expense" }));
    expect(await dialog.findByText(message)).toBeVisible();
    expect(screen.queryByText("PRIVATE RAW ERROR")).toBeNull();
    expect(writes[0]?.body).toEqual({ action: "VOID" });
  });
});

describe("a registrant who is not the payer", () => {
  const pending = () =>
    expense({
      status: "PENDING_PAYER",
      payerId: sam,
      payerName: "Sam",
      registeredById: alex,
      registeredByName: "Alex",
    });

  it("can void the expense while the payer has not answered, and sees who registered it", async () => {
    const writes = show({
      path: `/app/household/expenses/${expenseId}`,
      expenses: [pending()],
    });
    expect(await screen.findByText("Registered by")).toBeVisible();
    expect(
      screen.queryByRole("button", { name: "Confirm payment" }),
    ).not.toBeInTheDocument();
    fireEvent.click(
      await screen.findByRole("button", { name: "Void expense" }),
    );
    const dialog = within(
      await screen.findByRole("dialog", { name: "Void expense" }),
    );
    fireEvent.click(dialog.getByRole("button", { name: "Void expense" }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0]?.body).toEqual({ action: "VOID" });
  });

  it("loses the void once the payer confirmed", () => {
    expect(
      availableActions({ ...pending(), status: "CONFIRMED" }, alex),
    ).toEqual(["ACCEPT", "REJECT"]);
  });
});

describe("personal inbox", () => {
  const items: ApiSchemas["SharedExpenseInbox"]["items"] = [
    {
      expenseId,
      householdId,
      description: "Weekly groceries",
      expenseDate: "2026-12-10",
      totalMinor: "10001",
      payerId: sam,
      payerName: "Sam",
      displayName: "Sam",
      allocationMinor: "5001",
      action: "ALLOCATION_RESPONSE",
    },
    {
      expenseId: "0193d88a-9e4b-7ade-9856-a9c7ba23e6b1",
      householdId,
      description: "Internet",
      expenseDate: "2026-12-11",
      totalMinor: "4000",
      payerId: alex,
      payerName: "Alex",
      displayName: "Alex",
      allocationMinor: null,
      action: "PAYER_RESPONSE",
    },
    {
      expenseId: "0193d88a-9e4b-7ade-9856-a9c7ba23e6b2",
      householdId,
      description: "Old couch",
      expenseDate: "2026-12-01",
      totalMinor: "9000",
      payerId: sam,
      payerName: "Sam",
      displayName: "Sam",
      allocationMinor: "3000",
      action: "ALLOCATION_VOID_CONFIRMATION",
    },
  ];

  it("lists pending shares, payments and voids, with a counter in the navigation", async () => {
    show({ path: "/app/household/inbox", inbox: items });
    expect(await screen.findByText("Weekly groceries")).toBeVisible();
    expect(
      screen.getByText("Accept or reject your share: $50.01"),
    ).toBeVisible();
    // Context comes from the inbox item itself: who paid, without a detail
    // request per card.
    expect(screen.getAllByText("Paid by Sam")).toHaveLength(2);
    expect(screen.queryByText("Paid by Alex")).not.toBeInTheDocument();
    expect(
      screen.getByText("Confirm whether you paid this expense ($40.00)"),
    ).toBeVisible();
    expect(
      screen.getByText("Confirm the void of your share: $30.00"),
    ).toBeVisible();
    expect(
      screen.getAllByRole("button", { name: "Confirm payment" }),
    ).toHaveLength(1);
    expect(
      screen.getAllByRole("button", { name: "Confirm void" }),
    ).toHaveLength(1);
    const link = await screen.findByRole("link", { name: /My to-dos/ });
    expect(link).toHaveTextContent("3 shared expenses to answer");
    expect(
      within(screen.getByRole("navigation", { name: "Space" })).getByRole(
        "link",
        { name: /Household.*3 shared expenses to answer/ },
      ),
    ).toBeVisible();
  });

  it("answers from the inbox and refreshes the list", async () => {
    let remaining = items;
    const writes = show({
      path: "/app/household/inbox",
      inbox: remaining,
      respond: (write) => {
        if (write.path.endsWith("/commands")) remaining = [];
        return undefined;
      },
    });
    fireEvent.click(
      (await screen.findAllByRole("button", { name: "Reject my share" }))[0]!,
    );
    const dialog = within(
      await screen.findByRole("dialog", { name: "Reject my share" }),
    );
    fireEvent.click(
      await dialog.findByRole("button", { name: "Reject my share" }),
    );
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0]?.body).toEqual({ action: "REJECT" });
    expect(writes[0]?.path).toBe(
      `${root}/shared-expenses/${expenseId}/commands`,
    );
  });

  it("shows an empty state", async () => {
    show({ path: "/app/household/inbox", inbox: [] });
    expect(await screen.findByText("You have nothing pending.")).toBeVisible();
  });
});

describe("default split rule", () => {
  it("is visible to members but only admins can edit it", async () => {
    show({
      path: "/app/household",
      role: "MEMBER",
      rule: {
        splitMethod: "PERCENT",
        weights: [
          { userId: alex, basisPoints: 6000 },
          { userId: sam, basisPoints: 4000 },
        ],
      },
    });
    expect(await screen.findByText("Alex: 60 %")).toBeVisible();
    expect(screen.getByText("Sam: 40 %")).toBeVisible();
    expect(screen.getByText("Only an admin can change it.")).toBeVisible();
    expect(screen.queryByRole("button", { name: "Edit rule" })).toBeNull();
  });

  it("lets an admin change it and rejects weights that do not add up", async () => {
    const writes = show({ path: "/app/household" });
    fireEvent.click(await screen.findByRole("button", { name: "Edit rule" }));
    fireEvent.click(screen.getByRole("radio", { name: "Percentages" }));
    fireEvent.change(screen.getByLabelText("Alex’s percentage"), {
      target: { value: "70" },
    });
    fireEvent.change(screen.getByLabelText("Sam’s percentage"), {
      target: { value: "20" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Save rule" }));
    expect(
      await screen.findByText("Percentages must add up to 100 %."),
    ).toBeVisible();
    expect(writes).toHaveLength(0);
    fireEvent.change(screen.getByLabelText("Sam’s percentage"), {
      target: { value: "30" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Save rule" }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0]).toEqual({
      method: "PUT",
      path: root + "/shared-expenses/default-split",
      key: null,
      body: {
        splitMethod: "PERCENT",
        weights: [
          { userId: alex, basisPoints: 7000 },
          { userId: sam, basisPoints: 3000 },
        ],
      },
    });
  });
});

describe("sharedExpenseError", () => {
  function apiError(status: number, code: string, fields: string[] = []) {
    return toApiError(new Response(null, { status }), {
      error: { code, message: "raw", requestId: "r", details: { fields } },
    } as ApiSchemas["ErrorEnvelope"]);
  }

  it.each([
    [apiError(422, "INSUFFICIENT_CASH"), "sharedInsufficientCash"],
    [apiError(409, "FUNDING_ACCOUNT_ARCHIVED"), "sharedFundingArchived"],
    [
      apiError(409, "SHARED_EXPENSE_REVERSAL_REQUIRED"),
      "sharedReversalRequired",
    ],
    [apiError(409, "SHARED_EXPENSE_STATE_CONFLICT"), "sharedStateConflict"],
    [apiError(503, "TRANSIENT_CONFLICT"), "transientConflict"],
    [apiError(403, "FORBIDDEN"), "permissionError"],
    [apiError(404, "NOT_FOUND"), "notFound"],
    [
      apiError(400, "VALIDATION_FAILED", ["expenseDate"]),
      "sharedErrDateFuture",
    ],
    [apiError(400, "VALIDATION_FAILED", ["totalMinor"]), "sharedErrAmount"],
    [apiError(400, "VALIDATION_FAILED", ["other"]), "invalidInput"],
    [apiError(409, "IDEMPOTENCY_KEY_REUSED"), "sharedIdempotency"],
  ] as const)("maps %#", (error, expected) => {
    expect(sharedExpenseError(error)).toBe(expected);
  });
});

describe("pending attempts survive the dialog", () => {
  async function submitDinner(dialog: ReturnType<typeof within>) {
    fill(dialog, { description: "Dinner", amount: "10.00" });
    await chooseFunding(dialog);
    fireEvent.click(dialog.getByRole("button", { name: "Add expense" }));
  }

  it("reuses the key when a lost response is followed by close, reopen and resend", async () => {
    const writes = show({
      path: "/app/household/expenses",
      respond: (_write, attempt) => {
        if (attempt === 1) throw new TypeError("connection lost");
      },
    });
    let dialog = await openRegisterDialog();
    await submitDinner(dialog);
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(
      await dialog.findByText(/couldn’t reach|connection|network/i),
    ).toBeVisible();
    fireEvent.click(dialog.getByRole("button", { name: "Close" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

    dialog = await openRegisterDialog();
    await submitDinner(dialog);
    await waitFor(() => expect(writes).toHaveLength(2));
    expect(writes[0]?.key).toBeTruthy();
    expect(writes[1]?.key).toBe(writes[0]?.key);
    expect(writes[1]?.body).toEqual(writes[0]?.body);
  });

  it("starts a new attempt when the payload changed", async () => {
    const writes = show({
      path: "/app/household/expenses",
      respond: (_write, attempt) => {
        if (attempt === 1) throw new TypeError("connection lost");
      },
    });
    let dialog = await openRegisterDialog();
    await submitDinner(dialog);
    await waitFor(() => expect(writes).toHaveLength(1));
    fireEvent.click(await dialog.findByRole("button", { name: "Close" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

    dialog = await openRegisterDialog();
    fill(dialog, { description: "Dinner", amount: "12.00" });
    await chooseFunding(dialog);
    fireEvent.click(dialog.getByRole("button", { name: "Add expense" }));
    await waitFor(() => expect(writes).toHaveLength(2));
    expect(writes[1]?.key).not.toBe(writes[0]?.key);
  });

  it("forgets the key after a success so the next expense is a new one", async () => {
    const writes = show({ path: "/app/household/expenses" });
    let dialog = await openRegisterDialog();
    await submitDinner(dialog);
    await waitFor(() => expect(writes).toHaveLength(1));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    dialog = await openRegisterDialog();
    await submitDinner(dialog);
    await waitFor(() => expect(writes).toHaveLength(2));
    expect(writes[1]?.key).not.toBe(writes[0]?.key);
  });

  it("forgets the key after the server reports an idempotency conflict", async () => {
    const writes = show({
      path: "/app/household/expenses",
      respond: (_write, attempt) => {
        if (attempt === 1) return failure(409, "IDEMPOTENCY_KEY_REUSED");
      },
    });
    let dialog = await openRegisterDialog();
    await submitDinner(dialog);
    await waitFor(() => expect(writes).toHaveLength(1));
    fireEvent.click(await dialog.findByRole("button", { name: "Close" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    dialog = await openRegisterDialog();
    await submitDinner(dialog);
    await waitFor(() => expect(writes).toHaveLength(2));
    expect(writes[1]?.key).not.toBe(writes[0]?.key);
  });

  it("reuses the key of a command whose response was lost", async () => {
    const writes = show({
      path: `/app/household/expenses/${expenseId}`,
      expenses: [expense({ payerId: alex })],
      respond: (_write, attempt) => {
        if (attempt === 1) throw new TypeError("connection lost");
      },
    });
    for (let round = 0; round < 2; round++) {
      fireEvent.click(
        await screen.findByRole("button", { name: "Void expense" }),
      );
      const dialog = within(
        await screen.findByRole("dialog", { name: "Void expense" }),
      );
      fireEvent.click(
        await dialog.findByRole("button", { name: "Void expense" }),
      );
      await waitFor(() => expect(writes).toHaveLength(round + 1));
      if (round === 0) {
        await dialog.findByRole("button", { name: "Void expense" });
        fireEvent.click(dialog.getByRole("button", { name: "Close" }));
        await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
      }
    }
    expect(writes[1]?.key).toBe(writes[0]?.key);
  });
});

describe("after resolving from the inbox", () => {
  const inboxItems: ApiSchemas["SharedExpenseInbox"]["items"] = [
    {
      expenseId,
      householdId,
      description: "Weekly groceries",
      expenseDate: "2026-12-10",
      totalMinor: "10001",
      payerId: sam,
      payerName: "Sam",
      displayName: "Sam",
      allocationMinor: "5001",
      action: "ALLOCATION_RESPONSE",
    },
    {
      expenseId: "0193d88a-9e4b-7ade-9856-a9c7ba23e6b2",
      householdId,
      description: "Old couch",
      expenseDate: "2026-12-01",
      totalMinor: "9000",
      payerId: sam,
      payerName: "Sam",
      displayName: "Sam",
      allocationMinor: "3000",
      action: "ALLOCATION_RESPONSE",
    },
  ];

  async function reject(dialogName = "Reject my share") {
    fireEvent.click(
      (await screen.findAllByRole("button", { name: dialogName }))[0]!,
    );
    const dialog = within(
      await screen.findByRole("dialog", { name: dialogName }),
    );
    fireEvent.click(await dialog.findByRole("button", { name: dialogName }));
  }

  it("moves focus to the card that took its place", async () => {
    const inbox = [...inboxItems];
    show({
      path: "/app/household/inbox",
      inbox,
      respond: () => {
        inbox.shift();
        return undefined;
      },
    });
    await reject();
    await waitFor(() =>
      expect(screen.queryByText("Weekly groceries")).toBeNull(),
    );
    await waitFor(() =>
      expect(screen.getByText("Old couch").closest("li")).toHaveFocus(),
    );
    expect(document.body).not.toHaveFocus();
  });

  it("moves focus to the heading when nothing is left", async () => {
    const inbox = [inboxItems[0]!];
    show({
      path: "/app/household/inbox",
      inbox,
      respond: () => {
        inbox.shift();
        return undefined;
      },
    });
    await reject();
    expect(await screen.findByText("You have nothing pending.")).toBeVisible();
    await waitFor(() =>
      expect(
        screen.getByRole("heading", { level: 1, name: "My to-dos" }),
      ).toHaveFocus(),
    );
  });

  it("returns focus to the heading on the detail page", async () => {
    const list = [expense()];
    show({
      path: `/app/household/expenses/${expenseId}`,
      expenses: list,
      respond: () => {
        list[0] = expense({
          allocations: [
            {
              userId: alex,
              displayName: "Alex",
              amountMinor: "5001",
              allowedSettlementActions: [],
              status: "REJECTED",
            },
            {
              userId: sam,
              displayName: "Sam",
              amountMinor: "5000",
              allowedSettlementActions: [],
              status: "PAYER",
            },
          ],
          status: "DISPUTED",
        });
        return undefined;
      },
    });
    await reject();
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() =>
      expect(
        screen.getByRole("heading", { level: 1, name: "Weekly groceries" }),
      ).toHaveFocus(),
    );
  });
});

describe("an action that stopped being valid", () => {
  it("disables the submit and announces it after a state conflict", async () => {
    const list = [expense()];
    const writes = show({
      path: `/app/household/expenses/${expenseId}`,
      expenses: list,
      respond: () => {
        list[0] = expense({ status: "VOIDED" });
        return failure(409, "SHARED_EXPENSE_STATE_CONFLICT");
      },
    });
    fireEvent.click(
      await screen.findByRole("button", { name: "Accept my share" }),
    );
    const dialog = within(
      await screen.findByRole("dialog", { name: "Accept my share" }),
    );
    fireEvent.change(
      await dialog.findByRole("combobox", { name: "Your category" }),
      {
        target: { value: groceries },
      },
    );
    fireEvent.click(dialog.getByRole("button", { name: "Accept my share" }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(
      await dialog.findByText(/Close this dialog and check its status/),
    ).toBeVisible();
    const submit = dialog.getByRole("button", { name: "Accept my share" });
    expect(submit).toBeDisabled();
    fireEvent.click(submit);
    expect(writes).toHaveLength(1);
  });

  it("does not offer a submit when fresh data no longer allows the action", async () => {
    show({
      path: "/app/household/inbox",
      inbox: [
        {
          expenseId,
          householdId,
          description: "Weekly groceries",
          expenseDate: "2026-12-10",
          totalMinor: "10001",
          payerId: sam,
          payerName: "Sam",
          displayName: "Sam",
          allocationMinor: "5001",
          action: "ALLOCATION_RESPONSE",
        },
      ],
      // The inbox is stale: the expense was already voided.
      expenses: [expense({ status: "VOIDED" })],
    });
    fireEvent.click(
      await screen.findByRole("button", { name: "Reject my share" }),
    );
    const dialog = within(
      await screen.findByRole("dialog", { name: "Reject my share" }),
    );
    expect(
      await dialog.findByText(/Close this dialog and check its status/),
    ).toBeVisible();
    expect(
      dialog.getByRole("button", { name: "Reject my share" }),
    ).toBeDisabled();
  });
});

describe("server field errors", () => {
  it("shows an archived category on the category control", async () => {
    const writes = show({
      path: "/app/household/expenses",
      respond: () =>
        failure(400, "VALIDATION_FAILED", undefined, ["categoryId"]),
    });
    const dialog = await openRegisterDialog();
    fill(dialog, { description: "Market", amount: "20.00" });
    fireEvent.change(
      await dialog.findByRole("combobox", { name: "Account or card" }),
      {
        target: { value: accountId },
      },
    );
    fireEvent.change(
      await dialog.findByRole("combobox", { name: "Your category" }),
      {
        target: { value: groceries },
      },
    );
    fireEvent.click(dialog.getByRole("button", { name: "Add expense" }));
    await waitFor(() => expect(writes).toHaveLength(1));
    const category = await dialog.findByRole("combobox", {
      name: "Your category",
    });
    await waitFor(() =>
      expect(category).toHaveAttribute("aria-invalid", "true"),
    );
    const message = dialog.getByText("The chosen category isn’t available.");
    expect(category.getAttribute("aria-describedby")).toContain(message.id);
    // Exactly one place shows it: no duplicate general notice.
    expect(
      dialog.getAllByText("The chosen category isn’t available."),
    ).toHaveLength(1);
  });

  it("shows a future date reported by the server on the date control", async () => {
    show({
      path: "/app/household/expenses",
      respond: () =>
        failure(400, "VALIDATION_FAILED", undefined, ["expenseDate"]),
    });
    const dialog = await openRegisterDialog();
    fill(dialog, { description: "Dinner", amount: "10.00" });
    await chooseFunding(dialog);
    fireEvent.click(dialog.getByRole("button", { name: "Add expense" }));
    const date = dialog.getByLabelText("Date");
    await waitFor(() => expect(date).toHaveAttribute("aria-invalid", "true"));
    expect(date).toHaveAttribute("min", "1900-01-01");
  });
});

describe("malformed expense id", () => {
  it("shows not found without calling the API", async () => {
    show({ path: "/app/household/expenses/not-a-uuid" });
    expect(
      await screen.findByRole("heading", { name: "Page not found" }),
    ).toBeVisible();
    expect(reads.some((path) => path.includes("not-a-uuid"))).toBe(false);
  });
});
