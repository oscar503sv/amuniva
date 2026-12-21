import { webcrypto } from "node:crypto";
import { setTestFetch } from "../movement-form/test-request";
import { settlementError } from "../settlements/payment-dialog";
import { toApiError } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryHistory, RouterProvider } from "@tanstack/react-router";
import {
  fireEvent,
  cleanup,
  act,
  renderHook,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { publishRevocation } from "../../lib/household-revocation";
import {
  sharedExpenseKeys,
  useSharedExpenseInbox,
} from "../../lib/queries/shared-expenses";
import { settlementKey } from "../../lib/queries/settlements";
import { makeRouter } from "../../router";
import { todayInTimeZone } from "../../lib/effective-date";
import { availableActions } from "./expense-actions";
import { sharedExpenseError } from "../../lib/commands/shared-expenses";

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
  onClient?: (client: QueryClient) => void;
  role?: "ADMIN" | "MEMBER";
  former?: boolean;
  isDeparted?: () => boolean;
  isSignedOut?: () => boolean;
  sessionUserId?: () => string;
  sessionFailure?: () => number | undefined;
  profileEmail?: () => string;
  profileFailure?: () => number | undefined;
  spacesFailure?: () => number | undefined;
  departedCounterparty?: boolean;
  secondAdmin?: boolean;
  balances?: ApiSchemas["HouseholdPairBalance"][];
  payments?: ApiSchemas["HouseholdReimbursement"][];
  expenses?: Expense[];
  inbox?: ApiSchemas["SharedExpenseInbox"]["items"];
  inboxPage?: (before: string | null) => Response;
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
  let departed = options.former ?? false;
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
      role: role === "ADMIN" && !options.secondAdmin ? "MEMBER" : "ADMIN",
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
        case "/api/v1/auth/session": {
          const status = options.sessionFailure?.();
          if (status) return failure(status, "NOT_READY");
          if (options.isSignedOut?.()) return failure(401, "UNAUTHENTICATED");
          return Response.json({
            userId: options.sessionUserId?.() ?? alex,
            expiresAt: "2027-01-01T00:00:00Z",
          });
        }
        case "/api/v1/me/household-balances":
          return Response.json({
            balances: (options.balances ?? []).map((row) => ({
              ...row,
              displayName: "Sam from personal API",
              householdId,
            })),
            reimbursements: (options.payments ?? []).map((row) => ({
              ...row,
              displayName: "Sam from personal API",
              householdId,
            })),
          });
        case root + "/shared-expenses/balances":
          return Response.json(options.balances ?? []);
        case root + "/reimbursements":
          return Response.json(options.payments ?? []);
        case "/api/v1/me/profile": {
          const status = options.profileFailure?.();
          if (status)
            return failure(
              status,
              status === 401 ? "UNAUTHENTICATED" : "NOT_READY",
            );
          return Response.json({
            email: options.profileEmail?.() ?? "fixture@example.test",
            displayName: null,
            preferredLocale: "en",
            timeZone,
            remindersEnabled: true,
            emailVerified: true,
          });
        }
        case "/api/v1/spaces": {
          const status = options.spacesFailure?.();
          if (status) return failure(status, "NOT_READY");
          return Response.json([
            {
              id: personalId,
              kind: "PERSONAL",
              role: "OWNER",
              currencyCode: "USD",
              name: "Personal",
            },
            ...(!(departed || options.isDeparted?.())
              ? [
                  {
                    id: householdId,
                    kind: "HOUSEHOLD",
                    role,
                    currencyCode: "USD",
                    name: "My home",
                  },
                ]
              : []),
          ]);
        }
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
          return Response.json(
            options.departedCounterparty ? members.slice(0, 1) : members,
          );
        case root + "/invitations":
          return Response.json([]);
        case root + "/shared-expenses":
          return Response.json({
            items: expenses.map((item) => ({
              ...item,
              allocations: item.allocations.map((part) => ({
                ...part,
                allowedSettlementActions: [],
              })),
            })),
            nextCursor: null,
          });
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
          if (options.inboxPage)
            return options.inboxPage(
              new URL(request.url).searchParams.get("before"),
            );
          return Response.json({
            items: options.inbox ?? [],
            nextCursor: null,
          });
      }
      const detail = expenses.find(
        ({ id }) => pathname === `${root}/shared-expenses/${id}`,
      );
      if (detail) return Response.json(detail);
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
    if (request.method === "DELETE" && pathname === root + "/membership") {
      departed = true;
      return new Response(null, { status: 204 });
    }
    if (
      pathname.endsWith("/gift") ||
      pathname.endsWith("/confirm-gift") ||
      pathname.endsWith("/confirm-void")
    )
      return new Response(null, { status: 204 });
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
  options.onClient?.(router.options.context.queryClient);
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
    const submit = dialog.getByRole("button", { name: "Add expense" });
    fireEvent.click(submit);
    expect(submit).toHaveAttribute("aria-busy", "true");
    expect(dialog.getByRole("button", { name: "Close" })).toBeDisabled();
    fireEvent.click(submit);
    await waitFor(() => expect(writes).toHaveLength(1));
    await dialog.findByRole("group", { name: /The information changed/ });
    expect(submit).toBeDisabled();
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
    expect(
      await screen.findByText(
        "No shared expenses are waiting for your response.",
      ),
    ).toBeVisible();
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
    const close = dialog.getByRole("button", { name: "Close" });
    await waitFor(() => expect(close).toBeEnabled());
    fireEvent.click(close);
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
    const close = dialog.getByRole("button", { name: "Close" });
    await waitFor(() => expect(close).toBeEnabled());
    fireEvent.click(close);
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
        const close = dialog.getByRole("button", { name: "Close" });
        await waitFor(() => expect(close).toBeEnabled());
        fireEvent.click(close);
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
    expect(
      await screen.findByText(
        "No shared expenses are waiting for your response.",
      ),
    ).toBeVisible();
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

describe("household settlement", () => {
  const payment: ApiSchemas["HouseholdReimbursement"] = {
    id: expenseId,
    debtorId: alex,
    creditorId: sam,
    effectiveDate: "2026-12-10",
    amountMinor: "250",
    status: "PENDING_CONFIRMATION",
    disputeReason: null,
  };
  const owed = [
    {
      counterpartyId: sam,
      netMinor: "-1000",
      maxPayableMinor: "1000",
      openReimbursementCount: 0,
      canRegisterReimbursement: true,
    },
  ];
  const settledExpense = expense({
    allowedSettlementActions: ["ADJUST"],
    payerId: alex,
    payerName: "Alex",
    allocations: [
      {
        userId: alex,
        displayName: "Alex",
        amountMinor: "5000",
        allowedSettlementActions: [],
        status: "PAYER",
      },
      {
        userId: sam,
        displayName: "Sam",
        amountMinor: "5001",
        status: "ACCEPTED",
        allowedSettlementActions: ["FORGIVE"],
      },
    ],
  });

  it.each([
    ["-1000", "You owe Sam $10.00"],
    ["1000", "Sam owes you $10.00"],
    ["0", "You're even"],
  ])(
    "presents signed balances from the actor's perspective (%s)",
    async (netMinor, label) => {
      show({
        path: "/app/household/balances",
        balances: [
          {
            ...owed[0]!,
            netMinor,
            maxPayableMinor: "0",
            canRegisterReimbursement: false,
          },
        ],
      });
      expect(await screen.findByText(label)).toBeVisible();
      expect(
        screen.getByRole("heading", { name: "Household summary" }),
      ).toBeVisible();
      expect(reads).not.toContain(`${root}/accounts`);
    },
  );

  it("validates the reserved maximum, a private asset account and the profile date", async () => {
    const writes = show({
      path: "/app/household/balances",
      balances: [
        { ...owed[0]!, maxPayableMinor: "750", openReimbursementCount: 1 },
      ],
      payments: [payment],
      accounts: [
        { id: accountId, name: "Checking", type: "BANK" },
        { id: "card", name: "Credit card", type: "CREDIT_CARD" },
      ],
    });
    expect(
      await screen.findByText("Payment of $2.50 awaiting confirmation"),
    ).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Record payment" }));
    const form = within(
      await screen.findByRole("dialog", { name: "Record payment" }),
    );
    const amount = form.getByLabelText("Amount");
    const date = form.getByLabelText("Date");
    const submit = form.getByRole("button", { name: "Record payment" });
    expect(amount).toHaveValue("7.50");
    expect(date).toHaveValue(todayInTimeZone(timeZone));
    const account = await form.findByRole("combobox", {
      name: "Your account",
    });
    expect(
      form.queryByRole("option", { name: "Credit card" }),
    ).not.toBeInTheDocument();
    fireEvent.change(amount, { target: { value: "7.51" } });
    fireEvent.change(date, {
      target: { value: addDays(todayInTimeZone(timeZone), 1) },
    });
    fireEvent.click(submit);
    expect(
      await form.findByText("The amount exceeds the balance available to pay."),
    ).toBeVisible();
    expect(account).toHaveAttribute("aria-invalid", "true");
    expect(date).toHaveAttribute("aria-invalid", "true");
    expect(writes).toHaveLength(0);
    fireEvent.change(amount, { target: { value: "7.50" } });
    fireEvent.change(date, { target: { value: todayInTimeZone(timeZone) } });
    fireEvent.change(account, { target: { value: accountId } });
    fireEvent.click(submit);
    expect(submit).toHaveAttribute("aria-busy", "true");
    expect(form.getByRole("button", { name: "Close" })).toBeDisabled();
    fireEvent.click(submit);
    await waitFor(() =>
      expect(writes).toEqual([
        expect.objectContaining({
          path: root + "/reimbursements",
          key: expect.any(String),
          body: {
            amountMinor: "750",
            accountId,
            counterpartyId: sam,
            effectiveDate: todayInTimeZone(timeZone),
          },
        }),
      ]),
    );
  });

  it("shows the empty asset-account state", async () => {
    show({
      path: "/app/household/balances",
      balances: owed,
      accounts: [{ id: "card", type: "CREDIT_CARD", name: "Card" }],
    });
    fireEvent.click(
      await screen.findByRole("button", { name: "Record payment" }),
    );
    const form = within(
      await screen.findByRole("dialog", { name: "Record payment" }),
    );
    expect(await form.findByText(/Add an active bank/)).toBeVisible();
    expect(form.getByRole("button", { name: "Record payment" })).toBeDisabled();
  });

  it.each(["Confirm payment", "Dispute payment"] as const)(
    "handles an incoming payment in the personal inbox: %s",
    async (label) => {
      const writes = show({
        path: "/app/inbox",
        payments: [{ ...payment, debtorId: sam, creditorId: alex }],
      });
      expect(
        await screen.findByText(/Sam from personal API says they paid you/),
      ).toBeVisible();
      fireEvent.click(screen.getByRole("button", { name: label }));
      const form = within(await screen.findByRole("dialog", { name: label }));
      const confirm = label === "Confirm payment";
      if (confirm) {
        const account = await form.findByRole("combobox", {
          name: "Your account",
        });
        await form.findByRole("option", { name: "Checking" });
        fireEvent.change(account, { target: { value: accountId } });
      } else {
        const reason = form.getByRole("combobox", { name: "Dispute reason" });
        fireEvent.click(form.getByRole("button", { name: label }));
        expect(reason).toHaveAttribute("aria-invalid", "true");
        expect(writes).toHaveLength(0);
        expect(
          form.getByRole("option", { name: "Other reason" }),
        ).toBeVisible();
        expect(
          form.getByRole("option", { name: "I did not receive the payment" }),
        ).toBeVisible();
        fireEvent.change(reason, { target: { value: "WRONG_AMOUNT" } });
      }
      fireEvent.click(form.getByRole("button", { name: label }));
      await waitFor(() =>
        expect(writes).toEqual([
          expect.objectContaining({
            path: `/api/v1/me/household-balances/${householdId}/reimbursements/${expenseId}/commands`,
            body: {
              action: confirm ? "CONFIRM" : "DISPUTE",
              counterpartyId: sam,
              ...(confirm ? { accountId } : { reason: "WRONG_AMOUNT" }),
            },
          }),
        ]),
      );
    },
  );

  it("allows a payer to cancel a disputed payment", async () => {
    const writes = show({
      path: "/app/household/balances",
      payments: [{ ...payment, status: "DISPUTED" }],
    });
    expect(await screen.findByText("Disputed payment of $2.50")).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Cancel payment" }));
    const form = within(
      await screen.findByRole("dialog", { name: "Cancel payment" }),
    );
    fireEvent.click(form.getByRole("button", { name: "Cancel payment" }));
    await waitFor(() =>
      expect(writes[0]?.body).toEqual({
        action: "CANCEL",
        counterpartyId: sam,
      }),
    );
  });

  it("forgives an allocation using the payer's category", async () => {
    const writes = show({
      path: `/app/household/expenses/${expenseId}`,
      expenses: [settledExpense],
    });
    fireEvent.click(
      await screen.findByRole("button", { name: "Forgive share" }),
    );
    const form = within(
      await screen.findByRole("dialog", { name: "Forgive share" }),
    );
    expect(form.getByText(/Sam will no longer owe you/)).toBeVisible();
    fireEvent.change(
      await form.findByRole("combobox", { name: "Your category" }),
      { target: { value: groceries } },
    );
    fireEvent.click(form.getByRole("button", { name: "Forgive share" }));
    await waitFor(() =>
      expect(writes[0]).toMatchObject({
        path: `${root}/shared-expenses/${expenseId}/gift`,
        body: { participantId: sam, categoryId: groceries },
      }),
    );
    await waitFor(() =>
      expect(
        screen.queryByRole("dialog", { name: "Forgive share" }),
      ).not.toBeInTheDocument(),
    );
  });

  it("confirms a forgiven share from the personal inbox after leaving", async () => {
    const writes = show({
      path: "/app/inbox",
      former: true,
      inbox: [
        {
          expenseId,
          householdId,
          payerId: sam,
          payerName: "Legacy payer name",
          displayName: "Sam",
          description: "Groceries",
          expenseDate: "2026-12-10",
          totalMinor: "1000",
          allocationMinor: "500",
          action: "GIFT_CONFIRMATION",
        },
      ],
    });
    expect(
      await screen.findByText(
        "Sam forgave your $5.00 share. Confirm to remove it from your budget.",
      ),
    ).toBeVisible();
    const confirm = screen.getByRole("button", { name: "Confirm forgiveness" });
    await waitFor(() => expect(confirm).toBeEnabled());
    fireEvent.click(confirm);
    await waitFor(() =>
      expect(writes[0]).toMatchObject({
        path: `/api/v1/me/shared-expense-inbox/${householdId}/${expenseId}/confirm-gift`,
        key: expect.any(String),
      }),
    );
    expect(reads).not.toContain(root + "/members");
  });

  it("distinguishes required, invalid and future adjustment dates", async () => {
    const writes = show({
      path: `/app/household/expenses/${expenseId}`,
      expenses: [settledExpense],
    });
    fireEvent.click(
      await screen.findByRole("button", { name: "Record adjustment" }),
    );
    const form = within(
      await screen.findByRole("dialog", { name: "Record adjustment" }),
    );
    const date = form.getByLabelText("Date");
    for (const [value, message] of [
      ["", "Enter a date."],
      ["1899-12-31", "Choose a valid date."],
      ["2099-01-01", "The date can’t be later than today."],
    ] as const) {
      fireEvent.change(date, { target: { value } });
      fireEvent.click(form.getByRole("button", { name: "Record adjustment" }));
      expect(date).toHaveAccessibleDescription(message);
    }
    expect(writes).toHaveLength(0);
  });

  it("registers a signed adjustment against the original expense", async () => {
    const writes = show({
      path: `/app/household/expenses/${expenseId}`,
      expenses: [settledExpense],
    });
    fireEvent.click(
      await screen.findByRole("button", { name: "Record adjustment" }),
    );
    const form = within(
      await screen.findByRole("dialog", { name: "Record adjustment" }),
    );
    fireEvent.change(form.getByLabelText("Adjustment amount"), {
      target: { value: "-2.35" },
    });
    fireEvent.change(form.getByRole("combobox", { name: "Split" }), {
      target: { value: "equal" },
    });
    await chooseFunding(form);
    fireEvent.click(form.getByRole("button", { name: "Record adjustment" }));
    await waitFor(() =>
      expect(writes[0]).toMatchObject({
        path: `${root}/shared-expenses/${expenseId}/adjustments`,
        body: {
          deltaMinor: "-235",
          accountId,
          categoryId: groceries,
          splitMethod: "EQUAL",
          members: [{ userId: alex }, { userId: sam }],
        },
      }),
    );
  });

  it("redirects to the personal space and keeps former household balances payable", async () => {
    const writes = show({
      path: "/app/household",
      role: "MEMBER",
      balances: owed,
    });
    fireEvent.click(
      await screen.findByRole("button", { name: "Leave household" }),
    );
    const form = within(
      await screen.findByRole("dialog", { name: "Leave household" }),
    );
    expect(form.getByText(/lose access to the household/)).toBeVisible();
    const leave = form.getByRole("button", { name: "Leave household" });
    await waitFor(() => expect(leave).toBeEnabled());
    fireEvent.click(leave);
    expect(
      await screen.findByRole("heading", {
        name: "Balances with former household members",
      }),
    ).toBeVisible();
    expect(screen.queryByText("My home")).not.toBeInTheDocument();
    expect(
      await screen.findByText("You owe Sam from personal API $10.00"),
    ).toBeVisible();
    fireEvent.click(
      await screen.findByRole("button", { name: "Record payment" }),
    );
    const pay = within(
      await screen.findByRole("dialog", { name: "Record payment" }),
    );
    const account = await pay.findByRole("combobox", {
      name: "Your account",
    });
    await pay.findByRole("option", { name: "Checking" });
    fireEvent.change(account, { target: { value: accountId } });
    fireEvent.click(pay.getByRole("button", { name: "Record payment" }));
    await waitFor(() =>
      expect(writes.map(({ path }) => path)).toEqual([
        root + "/membership",
        `/api/v1/me/household-balances/${householdId}/reimbursements`,
      ]),
    );
  });

  it("warns the final member about archival and pending invitations before leaving", async () => {
    const writes = show({ path: "/app/household", departedCounterparty: true });
    fireEvent.click(
      await screen.findByRole("button", { name: "Leave household" }),
    );
    const form = within(
      await screen.findByRole("dialog", { name: "Leave household" }),
    );
    expect(
      form.getByText(
        /last member of “My home”.*archive the household and revoke all pending invitations/,
      ),
    ).toBeVisible();
    expect(form.queryByRole("button", { name: "Leave household" })).toBeNull();
    expect(writes).toHaveLength(0);
    fireEvent.click(
      form.getByRole("button", { name: "Leave and archive household" }),
    );
    await waitFor(() => expect(writes[0]?.path).toBe(root + "/membership"));
  });

  it("shows the last-admin instruction on a stale membership conflict", async () => {
    show({
      path: "/app/household",
      secondAdmin: true,
      respond: () => failure(409, "LAST_ADMIN"),
    });
    fireEvent.click(
      await screen.findByRole("button", { name: "Leave household" }),
    );
    const form = within(
      await screen.findByRole("dialog", { name: "Leave household" }),
    );
    const leave = form.getByRole("button", { name: "Leave household" });
    await waitFor(() => expect(leave).toBeEnabled());
    fireEvent.click(leave);
    expect(
      await form.findByText(
        "Assign another administrator before leaving the household.",
      ),
    ).toBeVisible();
  });

  it("offers administrative close when a pending payer has left", async () => {
    const writes = show({
      path: `/app/household/expenses/${expenseId}`,
      departedCounterparty: true,
      expenses: [expense({ status: "PENDING_PAYER" })],
    });
    fireEvent.click(
      await screen.findByRole("button", { name: "Close expense" }),
    );
    const form = within(
      await screen.findByRole("dialog", { name: "Close expense" }),
    );
    expect(
      form.getByText(/former member left this expense blocked/),
    ).toBeVisible();
    fireEvent.click(form.getByRole("button", { name: "Close expense" }));
    await waitFor(() =>
      expect(writes[0]?.body).toEqual({ action: "ADMIN_CLOSE" }),
    );
  });

  it("places validation errors on the corresponding control", async () => {
    show({
      path: "/app/household/balances",
      balances: owed,
      respond: () =>
        failure(400, "VALIDATION_FAILED", undefined, ["effectiveDate"]),
    });
    fireEvent.click(
      await screen.findByRole("button", { name: "Record payment" }),
    );
    const form = within(
      await screen.findByRole("dialog", { name: "Record payment" }),
    );
    const account = await form.findByRole("combobox", {
      name: "Your account",
    });
    await form.findByRole("option", { name: "Checking" });
    fireEvent.change(account, { target: { value: accountId } });
    fireEvent.click(form.getByRole("button", { name: "Record payment" }));
    await waitFor(() =>
      expect(form.getByLabelText("Date")).toHaveAttribute(
        "aria-invalid",
        "true",
      ),
    );
    expect(form.queryByText("PRIVATE RAW ERROR")).not.toBeInTheDocument();
  });

  it.each([
    [403, "FORBIDDEN", "permissionError"],
    [404, "NOT_FOUND", "notFound"],
    [422, "INSUFFICIENT_AVAILABLE", "settlementAvailable"],
    [422, "INSUFFICIENT_EARMARK", "settlementEarmark"],
    [422, "INSUFFICIENT_CASH", "sharedInsufficientCash"],
    [409, "SHARED_EXPENSE_STATE_CONFLICT", "sharedStateConflict"],
    [409, "OPEN_REIMBURSEMENT_LIMIT", "reimbursementOpenLimit"],
  ] as const)("maps payment errors (%s %s)", (status, code, message) => {
    expect(
      settlementError(
        toApiError(new Response(null, { status }), {
          error: {
            code,
            details: {},
            requestId: "test",
            message: "PRIVATE RAW ERROR",
          },
        }),
      ),
    ).toBe(message);
  });

  it.each([true, false])(
    "keeps the dispute reason visible after cancellation (debtor: %s)",
    async (debtor) => {
      const parties = debtor
        ? { debtorId: alex, creditorId: sam }
        : { debtorId: sam, creditorId: alex };
      show({
        path: "/app/household/balances",
        payments: [
          {
            ...payment,
            ...parties,
            status: "CANCELLED",
            disputeReason: "NOT_RECEIVED",
          },
        ],
      });
      fireEvent.click(await screen.findByText("Payment history"));
      expect(screen.getByText("Cancelled payment of $2.50")).toBeVisible();
      expect(screen.getByText(/I did not receive the payment/)).toBeVisible();
      expect(
        screen.queryByRole("button", { name: "Cancel payment" }),
      ).not.toBeInTheDocument();
    },
  );

  it.each(["VOID", "ADJUST", undefined] as const)(
    "gates settlement actions on server eligibility (%s)",
    async (action) => {
      show({
        path: `/app/household/expenses/${expenseId}`,
        expenses: [
          {
            ...settledExpense,
            allowedSettlementActions: action ? [action] : [],
          },
        ],
      });
      await screen.findByRole("heading", { name: settledExpense.description });
      expect(
        Boolean(screen.queryByRole("button", { name: "Void expense" })),
      ).toBe(action === "VOID");
      expect(
        Boolean(screen.queryByRole("button", { name: "Record adjustment" })),
      ).toBe(action === "ADJUST");
    },
  );

  it("explains the bounded payment history when a read reaches its limit", async () => {
    show({
      path: "/app/household/balances",
      payments: Array.from({ length: 50 }, (_, index) => ({
        ...payment,
        id: String(index),
        status: "CONFIRMED",
      })),
    });
    expect(
      await screen.findByText(
        /Showing up to 100 open payments and the 50 most recent/,
      ),
    ).toBeVisible();
  });

  it("replays a personal administrative confirmation across a new router after departure", async () => {
    vi.stubGlobal("crypto", webcrypto);
    try {
      async function attempt() {
        const writes = show({
          path: "/app/inbox",
          former: true,
          respond: () => failure(503, "NOT_READY"),
          inbox: [
            {
              expenseId,
              householdId,
              payerId: sam,
              payerName: "Legacy payer name",
              displayName: "Sam",
              description: "Groceries under administrative closure",
              expenseDate: "2026-12-10",
              occurredOn: "2026-12-18",
              allocationDeltaMinor: "-500",
              allocationMinor: "500",
              action: "ADMIN_VOID_CONFIRMATION",
            },
          ],
        });
        const confirm = await screen.findByRole("button", {
          name: "Confirm void",
        });
        expect(
          screen.getByRole("heading", {
            name: "Groceries under administrative closure",
          }),
        ).toBeVisible();
        expect(screen.getByText("Dec 18, 2026")).toHaveAttribute(
          "datetime",
          "2026-12-18",
        );
        expect(screen.getByText(/-\$5\.00/)).toBeVisible();
        expect(screen.queryByText("$0.00")).not.toBeInTheDocument();
        await waitFor(() => expect(confirm).toBeEnabled());
        fireEvent.click(confirm);
        await screen.findByText(/The service is having a temporary problem/);
        expect(writes[0]?.path).toBe(
          `/api/v1/me/shared-expense-inbox/${householdId}/${expenseId}/confirm-void`,
        );
        expect(reads).not.toContain(root + "/members");
        return writes[0]?.key;
      }
      const first = await attempt();
      cleanup();
      expect(first).toEqual(expect.any(String));
      expect(await attempt()).toBe(first);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it.each(["Confirm payment", "Dispute payment", "Cancel payment"] as const)(
    "moves focus after the modal unmounts for %s",
    async (label) => {
      const outgoing = label === "Cancel payment";
      const row = outgoing
        ? { ...payment }
        : { ...payment, debtorId: sam, creditorId: alex };
      show({
        path: outgoing ? "/app/household/balances" : "/app/inbox",
        payments: [row],
        respond: () => {
          row.status = "CANCELLED";
          return undefined;
        },
      });
      const heading = await screen.findByRole("heading", {
        name: outgoing
          ? "Balances with current members"
          : "Payments to confirm",
      });
      const open = await screen.findByRole("button", { name: label });
      open.focus();
      fireEvent.click(open);
      const modal = await screen.findByRole("dialog", { name: label });
      const form = within(modal);
      const focus = HTMLElement.prototype.focus;
      const duringModal = vi
        .spyOn(HTMLElement.prototype, "focus")
        .mockImplementation(function (this: HTMLElement, options) {
          if (!modal.hasAttribute("open") || modal.contains(this))
            focus.call(this, options);
        });
      try {
        if (label === "Confirm payment") {
          await form.findByRole("option", { name: "Checking" });
          fireEvent.change(
            form.getByRole("combobox", { name: "Your account" }),
            { target: { value: accountId } },
          );
        }
        if (label === "Dispute payment")
          fireEvent.change(
            form.getByRole("combobox", { name: "Dispute reason" }),
            { target: { value: "OTHER" } },
          );
        fireEvent.click(form.getByRole("button", { name: label }));
        await waitFor(() => expect(heading).toHaveFocus());
        expect(modal).not.toBeInTheDocument();
        expect(open).not.toBeInTheDocument();
      } finally {
        duringModal.mockRestore();
      }
    },
  );

  it("keeps a former member's balance on the dashboard only", async () => {
    show({
      path: "/app/household/balances",
      balances: owed,
      departedCounterparty: true,
    });
    const link = await screen.findByRole("link", {
      name: "Settle balances with former members from My space",
    });
    expect(
      screen.queryByRole("button", { name: "Record payment" }),
    ).not.toBeInTheDocument();
    fireEvent.click(link);
    expect(
      await screen.findByText("You owe Sam from personal API $10.00"),
    ).toBeVisible();
    expect(
      screen.getByRole("button", { name: "Record payment" }),
    ).toBeVisible();
    expect(
      screen.getByRole("heading", {
        name: "Balances with former household members",
      }),
    ).toHaveFocus();
  });

  it("hides the former-member section when there are only current-member balances", async () => {
    show({ path: "/app", balances: owed });
    await waitFor(() => expect(reads).toContain(root + "/members"));
    expect(
      screen.queryByRole("heading", {
        name: "Balances with former household members",
      }),
    ).not.toBeInTheDocument();
  });

  it("disables recording when the pair has ten open payments in both directions", async () => {
    show({
      path: "/app/household/balances",
      balances: [
        {
          ...owed[0]!,
          openReimbursementCount: 10,
          canRegisterReimbursement: false,
        },
      ],
      payments: Array.from({ length: 2 }, (_, index) => ({
        ...payment,
        id: String(index),
        amountMinor: "10",
        ...(index % 2 && {
          debtorId: sam,
          creditorId: alex,
          status: "DISPUTED" as const,
        }),
      })),
    });
    expect(
      await screen.findByRole("button", { name: "Record payment" }),
    ).toBeDisabled();
    expect(
      screen.getByText(/too many open payments with this person/),
    ).toBeVisible();
    expect(
      screen.getByRole("button", { name: "Record payment" }),
    ).toHaveAccessibleDescription(/too many open payments with this person/);
    expect(screen.getAllByText("Dec 10, 2026")).toHaveLength(2);
  });

  it.each([false, true])(
    "uses the server maximum with a VOIDING adjustment (former member: %s)",
    async (former) => {
      show({
        path: former ? "/app" : "/app/household/balances",
        former,
        expenses: [
          expense({ status: "VOIDING", adjustmentOf: sam, deltaMinor: "1244" }),
        ],
        balances: [
          { ...owed[0]!, maxPayableMinor: "378", openReimbursementCount: 3 },
        ],
        payments: [{ ...payment, status: "DISPUTED", amountMinor: "25" }],
      });
      fireEvent.click(
        await screen.findByRole("button", { name: "Record payment" }),
      );
      const form = within(
        await screen.findByRole("dialog", { name: "Record payment" }),
      );
      expect(form.getByLabelText("Amount")).toHaveValue("3.78");
      expect(form.getByText("Maximum available: $3.78")).toBeVisible();
    },
  );

  it("hides registration and the limit notice when the server blocks a pair below ten open payments", async () => {
    show({
      path: "/app/household/balances",
      balances: [
        {
          ...owed[0]!,
          openReimbursementCount: 9,
          canRegisterReimbursement: false,
        },
      ],
    });
    await screen.findByText("You owe Sam $10.00");
    expect(
      screen.queryByRole("button", { name: "Record payment" }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByText(/too many open payments/),
    ).not.toBeInTheDocument();
  });

  it("clears only the departed household's queries and pending attempts", async () => {
    const slot = `amuniva:shared-expense-attempt:${alex}/${householdId}:register`;
    const other = `amuniva:shared-expense-attempt:${alex}/${personalId}:register`;
    sessionStorage.setItem(slot, "test");
    sessionStorage.setItem(other, "keep");
    let client: QueryClient | undefined;
    try {
      show({
        path: "/app/household",
        role: "MEMBER",
        balances: owed,
        onClient: (queryClient) => {
          client = queryClient;
          client.setQueryData(
            sharedExpenseKeys.detail(householdId, expenseId),
            settledExpense,
          );
          client.setQueryData(settlementKey(householdId), []);
          client.setQueryData(["finance", personalId, "fixture"], "keep");
        },
      });
      fireEvent.click(
        await screen.findByRole("button", { name: "Leave household" }),
      );
      const form = within(
        await screen.findByRole("dialog", { name: "Leave household" }),
      );
      const leave = form.getByRole("button", { name: "Leave household" });
      await waitFor(() => expect(leave).toBeEnabled());
      fireEvent.click(leave);
      expect(
        await screen.findByText("You owe Sam from personal API $10.00"),
      ).toBeVisible();
      expect(sessionStorage.getItem(slot)).toBeNull();
      expect(sessionStorage.getItem(other)).toBe("keep");
      expect(
        client?.getQueryData(sharedExpenseKeys.detail(householdId, expenseId)),
      ).toBeUndefined();
      expect(client?.getQueryData(settlementKey(householdId))).toBeUndefined();
      expect(client?.getQueryData(["finance", personalId, "fixture"])).toBe(
        "keep",
      );
    } finally {
      sessionStorage.removeItem(slot);
      sessionStorage.removeItem(other);
    }
  });

  it("labels adjustments and uses the signed total and share in the list and detail", async () => {
    show({
      path: "/app/household/expenses",
      expenses: [
        expense({
          adjustmentOf: sam,
          deltaMinor: "-10001",
          allocations: [
            {
              userId: alex,
              displayName: "Alex",
              amountMinor: "5001",
              allowedSettlementActions: [],
              allocationDeltaMinor: "-4999",
              status: "ACCEPTED",
            },
          ],
        }),
      ],
    });
    expect(
      await screen.findByText("Adjustment", { exact: true }),
    ).toBeVisible();
    expect(screen.getByText("-$100.01", { exact: true })).toBeVisible();
    expect(screen.getByText(/-\$49\.99/)).toBeVisible();
    fireEvent.click(screen.getByRole("link", { name: /Weekly groceries/ }));
    expect(await screen.findByText("-$49.99", { exact: true })).toBeVisible();
    expect(
      screen.getByRole("link", { name: /Adjustment.*View original expense/ }),
    ).toHaveAttribute("href", `/app/household/expenses/${sam}`);
  });

  it("shows signed totals and shares on an inbox adjustment", async () => {
    show({
      path: "/app/inbox",
      inbox: [
        {
          expenseId,
          householdId,
          payerId: sam,
          payerName: "Sam",
          displayName: "Sam",
          description: "Groceries refund",
          expenseDate: "2026-12-12",
          action: "ALLOCATION_RESPONSE",
          adjustmentOf: sam,
          deltaMinor: "-1000",
          totalMinor: "1000",
          allocationMinor: "500",
          allocationDeltaMinor: "-499",
        },
      ],
    });
    expect(
      await screen.findByRole("heading", { name: "Groceries refund" }),
    ).toBeVisible();
    expect(screen.getByText("Adjustment", { exact: true })).toBeVisible();
    expect(screen.getByText("-$10.00", { exact: true })).toBeVisible();
    expect(screen.getByText(/-\$4\.99/)).toBeVisible();
  });

  it("hides forgiveness when the server withholds it on an accepted allocation", async () => {
    show({
      path: `/app/household/expenses/${expenseId}`,
      expenses: [
        {
          ...settledExpense,
          allocations: settledExpense.allocations.map((allocation) => ({
            ...allocation,
            allowedSettlementActions: [],
          })),
        },
      ],
    });
    await screen.findByRole("heading", { name: settledExpense.description });
    expect(
      screen.queryByRole("button", { name: "Forgive share" }),
    ).not.toBeInTheDocument();
  });

  const sharedTask = (
    overrides: Partial<ApiSchemas["SharedExpenseInbox"]["items"][number]> = {},
  ): ApiSchemas["SharedExpenseInbox"]["items"][number] => ({
    expenseId,
    householdId,
    payerId: sam,
    payerName: "Sam",
    displayName: "Sam",
    description: "Private household groceries",
    expenseDate: "2026-12-10",
    totalMinor: "10001",
    allocationMinor: "5001",
    action: "ALLOCATION_RESPONSE",
    ...overrides,
  });

  it.each(["broadcast", "storage"] as const)(
    "clears another tab's household snapshot via %s",
    async (transport) => {
      const messages: unknown[] = [];
      class Channel {
        static channels = new Set<Channel>();
        onmessage?: (event: MessageEvent) => void;
        constructor() {
          Channel.channels.add(this);
        }
        postMessage(data: unknown) {
          messages.push(data);
          for (const peer of Channel.channels)
            if (peer !== this)
              peer.onmessage?.(new MessageEvent("message", { data }));
        }
        close() {
          Channel.channels.delete(this);
        }
      }
      vi.stubGlobal(
        "BroadcastChannel",
        transport === "broadcast" ? Channel : undefined,
      );
      const slot = `amuniva:shared-expense-attempt:${alex}/${householdId}:register`;
      sessionStorage.setItem(slot, "test");
      const inbox = [sharedTask()];
      let expelled = false;
      let signedOut = false;
      let client: QueryClient | undefined;
      try {
        show({
          path: "/app/inbox",
          inbox,
          isDeparted: () => expelled,
          isSignedOut: () => signedOut,
          onClient: (queryClient) => {
            client = queryClient;
            client.setQueryData(
              sharedExpenseKeys.detail(householdId, expenseId),
              expense(),
            );
          },
        });
        await screen.findByRole("heading", {
          name: "Private household groceries",
        });
        fireEvent.click(
          screen.getByRole("button", { name: "Accept my share" }),
        );
        await screen.findByRole("dialog", { name: "Accept my share" });
        inbox.length = 0;
        expelled = true;
        if (transport === "broadcast") {
          publishRevocation(householdId);
          expect(messages).toEqual([{ spaceId: householdId }]);
        } else {
          const writes = vi.spyOn(Storage.prototype, "setItem");
          publishRevocation(householdId);
          expect(writes).toHaveBeenCalledWith(
            "amuniva:revocation",
            JSON.stringify({ spaceId: householdId }),
          );
          writes.mockRestore();
          fireEvent(
            window,
            new StorageEvent("storage", {
              key: "amuniva:revocation",
              newValue: JSON.stringify({ spaceId: householdId }),
            }),
          );
        }
        await waitFor(() =>
          expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
        );
        await waitFor(() =>
          expect(
            screen.queryByText("Private household groceries"),
          ).not.toBeInTheDocument(),
        );
        await waitFor(() =>
          expect(
            client?.getQueryData(
              sharedExpenseKeys.detail(householdId, expenseId),
            ),
          ).toBeUndefined(),
        );
        expect(sessionStorage.getItem(slot)).toBeNull();
        signedOut = true;
        fireEvent(
          window,
          new StorageEvent("storage", {
            key: "amuniva:revocation",
            newValue: JSON.stringify({ spaceId: null }),
          }),
        );
        await screen.findByRole("heading", { name: "Sign in" });
      } finally {
        cleanup();
        vi.unstubAllGlobals();
        sessionStorage.removeItem(slot);
      }
    },
  );

  function remoteSignal(spaceId: string | null) {
    fireEvent(
      window,
      new StorageEvent("storage", {
        key: "amuniva:revocation",
        newValue: JSON.stringify({ spaceId }),
      }),
    );
  }

  it.each(["focus", "visibilitychange"] as const)(
    "clears the former session on %s without a broadcast",
    async (event) => {
      let actor = alex;
      let client: QueryClient | undefined;
      show({
        path: "/app/inbox",
        sessionUserId: () => actor,
        onClient: (value) => {
          client = value;
        },
      });
      await screen.findByRole("heading", { name: "Personal inbox" });
      await waitFor(() =>
        expect(
          client?.getQueryData(["session", "settlement-identity"]),
        ).toMatchObject({ userId: alex }),
      );
      client?.setQueryData(["fixture-private"], "previous identity");
      actor = sam;
      fireEvent(event === "focus" ? window : document, new Event(event));
      await screen.findByRole("heading", { name: "Sign in" });
      expect(client?.getQueryData(["fixture-private"])).toBeUndefined();
    },
  );

  it.each([
    "same user",
    "different user",
    "profile unavailable",
    "profile unauthorized",
  ] as const)(
    "checks the cached profile if the initial session read failed (%s)",
    async (scenario) => {
      let outage = true;
      let client: QueryClient | undefined;
      const actor = scenario === "different user" ? sam : alex;
      show({
        path: "/app/inbox",
        sessionFailure: () => (outage ? 503 : undefined),
        sessionUserId: () => actor,
        profileEmail: () =>
          !outage && scenario === "different user"
            ? "other@example.test"
            : "fixture@example.test",
        profileFailure: () =>
          outage
            ? undefined
            : scenario === "profile unavailable"
              ? 503
              : scenario === "profile unauthorized"
                ? 401
                : undefined,
        onClient: (value) => {
          client = value;
        },
      });
      await screen.findByRole("heading", { name: "Personal inbox" });
      await waitFor(() =>
        expect(
          client?.getQueryState(["session", "settlement-identity"])?.status,
        ).toBe("error"),
      );
      client?.setQueryData(["fixture-private"], "old profile");
      if (scenario === "different user") {
        // A late settlement query may already have seen the new cookie.
        client?.setQueryData(["session", "settlement-identity"], {
          userId: sam,
        });
      }
      outage = false;
      fireEvent.focus(window);
      await waitFor(() =>
        expect(
          reads.filter((path) => path === "/api/v1/me/profile"),
        ).toHaveLength(2),
      );
      if (
        scenario === "different user" ||
        scenario === "profile unauthorized"
      ) {
        await screen.findByRole("heading", { name: "Sign in" });
        expect(client?.getQueryData(["fixture-private"])).toBeUndefined();
      } else {
        if (scenario === "same user")
          await waitFor(() =>
            expect(
              client?.getQueryData(["session", "settlement-identity"]),
            ).toMatchObject({ userId: alex }),
          );
        expect(
          screen.getByRole("heading", { name: "Personal inbox" }),
        ).toBeVisible();
        expect(client?.getQueryData(["fixture-private"])).toBe("old profile");
      }
    },
  );

  it("reuses the mounted membership notice and clears it on dismiss, return and navigation", async () => {
    let departed = false;
    let client: QueryClient | undefined;
    show({
      path: "/app/inbox",
      isDeparted: () => departed,
      onClient: (value) => {
        client = value;
      },
    });
    await screen.findByRole("heading", { name: "Personal inbox" });
    const dashboardStatuses = Array.from(
      document.querySelectorAll(".dashboard [role=status]"),
    );
    async function membership(isDeparted: boolean) {
      departed = isDeparted;
      await client?.invalidateQueries({ queryKey: ["spaces"] });
    }
    await membership(true);
    const notice = await screen.findByText(
      "You no longer belong to this household.",
    );
    expect(dashboardStatuses).toContain(notice);
    fireEvent.click(screen.getByRole("button", { name: "Dismiss notice" }));
    expect(notice).toBeInTheDocument();
    expect(notice).toBeEmptyDOMElement();
    expect(
      screen.getByRole("heading", { name: "Personal inbox" }),
    ).toHaveFocus();
    await membership(false);
    await membership(true);
    expect(
      await screen.findByText("You no longer belong to this household."),
    ).toBe(notice);
    await membership(false);
    await waitFor(() => expect(notice).toBeEmptyDOMElement());
    await membership(true);
    expect(
      await screen.findByText("You no longer belong to this household."),
    ).toBe(notice);
    fireEvent.click(
      within(screen.getByRole("navigation", { name: "Space" })).getByRole(
        "link",
        { name: "My space" },
      ),
    );
    await waitFor(() => expect(notice).toBeEmptyDOMElement());
  });

  it("ignores unverified logout and foreign household messages", async () => {
    const slot = `amuniva:shared-expense-attempt:${alex}/${householdId}:register`;
    sessionStorage.setItem(slot, "preserve");
    try {
      show({ path: "/app/household/balances", balances: owed });
      await screen.findByText("You owe Sam $10.00");
      const spacesReads = reads.filter(
        (path) => path === "/api/v1/spaces",
      ).length;
      remoteSignal("invalid");
      remoteSignal(personalId);
      remoteSignal(null);
      await waitFor(() => expect(reads).toContain("/api/v1/auth/session"));
      expect(reads.filter((path) => path === "/api/v1/spaces")).toHaveLength(
        spacesReads,
      );
      remoteSignal(householdId);
      await waitFor(() =>
        expect(reads.filter((path) => path === "/api/v1/spaces")).toHaveLength(
          spacesReads + 1,
        ),
      );
      expect(screen.getByText("You owe Sam $10.00")).toBeVisible();
      expect(sessionStorage.getItem(slot)).toBe("preserve");
    } finally {
      sessionStorage.removeItem(slot);
    }
  });

  it.each(["focus", "forbidden"] as const)(
    "cleans a remote expulsion when detected through %s",
    async (trigger) => {
      const slot = `amuniva:shared-expense-attempt:${alex}/${householdId}:register`;
      sessionStorage.setItem(slot, "test");
      let expelled = false;
      let client: QueryClient | undefined;
      const inbox = [sharedTask({ action: "PAYER_RESPONSE", payerId: alex })];
      try {
        show({
          path: "/app/inbox",
          inbox,
          isDeparted: () => expelled,
          expenses: [expense({ status: "PENDING_PAYER", payerId: alex })],
          onClient: (value) => {
            client = value;
          },
          respond: () => failure(403, "FORBIDDEN"),
        });
        fireEvent.click(
          await screen.findByRole("button", { name: "Confirm payment" }),
        );
        const modal = within(
          await screen.findByRole("dialog", { name: "Confirm you paid" }),
        );
        if (trigger === "forbidden") {
          await modal.findByRole("option", { name: "Checking" });
          fireEvent.change(
            modal.getByRole("combobox", { name: "Account or card" }),
            { target: { value: accountId } },
          );
          fireEvent.change(
            await modal.findByRole("combobox", { name: "Your category" }),
            { target: { value: groceries } },
          );
        }
        expelled = true;
        inbox.length = 0;
        if (trigger === "focus") fireEvent.focus(window);
        else
          fireEvent.click(
            modal.getByRole("button", { name: "Confirm payment" }),
          );
        await waitFor(() =>
          expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
        );
        await waitFor(() =>
          expect(
            client?.getQueryData(
              sharedExpenseKeys.detail(householdId, expenseId),
            ),
          ).toBeUndefined(),
        );
        expect(sessionStorage.getItem(slot)).toBeNull();
        expect(
          await screen.findByText("You no longer belong to this household."),
        ).toHaveAttribute("role", "status");
        expect(
          screen.getByRole("heading", { name: "Personal inbox" }),
        ).toHaveFocus();
      } finally {
        sessionStorage.removeItem(slot);
      }
    },
  );

  it.each(["/app/inbox", `/app/household/expenses/${expenseId}`])(
    "keeps the funded expense dialog and inputs during a temporary spaces error at %s",
    async (path) => {
      let outage = false;
      let client: QueryClient | undefined;
      show({
        path,
        onClient: (value) => {
          client = value;
        },
        spacesFailure: () => (outage ? 503 : undefined),
        inbox: [sharedTask({ action: "PAYER_RESPONSE", payerId: alex })],
        expenses: [expense({ status: "PENDING_PAYER", payerId: alex })],
      });
      fireEvent.click(
        await screen.findByRole("button", { name: "Confirm payment" }),
      );
      const form = within(
        await screen.findByRole("dialog", { name: "Confirm you paid" }),
      );
      await form.findByRole("option", { name: "Checking" });
      fireEvent.change(
        form.getByRole("combobox", { name: "Account or card" }),
        { target: { value: accountId } },
      );
      fireEvent.change(
        await form.findByRole("combobox", { name: "Your category" }),
        { target: { value: groceries } },
      );
      outage = true;
      fireEvent.focus(window);
      await waitFor(() =>
        expect(client?.getQueryState(["spaces"])?.status).toBe("error"),
      );
      expect(
        screen.getByRole("dialog", { name: "Confirm you paid" }),
      ).toBeVisible();
      expect(
        form.getByRole("combobox", { name: "Account or card" }),
      ).toHaveValue(accountId);
      expect(form.getByRole("combobox", { name: "Your category" })).toHaveValue(
        groceries,
      );
    },
  );

  it.each([403, 404])(
    "rechecks spaces when a household payment command returns %s",
    async (status) => {
      show({
        path: "/app/household/balances",
        payments: [payment],
        respond: () =>
          failure(status, status === 403 ? "FORBIDDEN" : "NOT_FOUND"),
      });
      fireEvent.click(
        await screen.findByRole("button", { name: "Cancel payment" }),
      );
      const form = within(
        await screen.findByRole("dialog", { name: "Cancel payment" }),
      );
      const count = reads.filter((read) => read === "/api/v1/spaces").length;
      fireEvent.click(form.getByRole("button", { name: "Cancel payment" }));
      await waitFor(() =>
        expect(
          reads.filter((read) => read === "/api/v1/spaces").length,
        ).toBeGreaterThan(count),
      );
      expect(
        screen.getByRole("dialog", { name: "Cancel payment" }),
      ).toBeVisible();
    },
  );

  it("uses the new server maximum after a payment conflict without replacing the entered fields", async () => {
    const row = { ...owed[0]!, maxPayableMinor: "4500" };
    const writes = show({
      path: "/app/household/balances",
      balances: [row],
      respond: () => {
        row.maxPayableMinor = "4200";
        return failure(409, "SHARED_EXPENSE_STATE_CONFLICT");
      },
    });
    fireEvent.click(
      await screen.findByRole("button", { name: "Record payment" }),
    );
    const form = within(
      await screen.findByRole("dialog", { name: "Record payment" }),
    );
    await form.findByRole("option", { name: "Checking" });
    const account = form.getByRole("combobox", { name: "Your account" });
    fireEvent.change(account, { target: { value: accountId } });
    fireEvent.click(form.getByRole("button", { name: "Record payment" }));
    expect(await form.findByText("Maximum available: $42.00")).toBeVisible();
    expect(form.getByLabelText("Amount")).toHaveValue("45.00");
    expect(account).toHaveValue(accountId);
    fireEvent.click(form.getByRole("button", { name: "Record payment" }));
    expect(writes).toHaveLength(1);
  });

  it("preserves the form when a former balance disappears during a conflict", async () => {
    const balances = [...owed];
    show({
      path: "/app",
      former: true,
      balances,
      respond: () => {
        balances.length = 0;
        return failure(409, "SHARED_EXPENSE_STATE_CONFLICT");
      },
    });
    fireEvent.click(
      await screen.findByRole("button", { name: "Record payment" }),
    );
    const form = within(
      await screen.findByRole("dialog", { name: "Record payment" }),
    );
    await form.findByRole("option", { name: "Checking" });
    fireEvent.change(form.getByRole("combobox", { name: "Your account" }), {
      target: { value: accountId },
    });
    fireEvent.click(form.getByRole("button", { name: "Record payment" }));
    expect(
      await form.findByText(/This action is no longer available/),
    ).toBeVisible();
    expect(form.getByRole("button", { name: "Record payment" })).toBeDisabled();
    expect(form.getByLabelText("Amount")).toHaveValue("10.00");
    expect(
      screen.queryByRole("heading", {
        name: "Balances with former household members",
      }),
    ).not.toBeInTheDocument();
  });

  it("blocks a dispute when a refreshed payment has been cancelled", async () => {
    const row: typeof payment = { ...payment, debtorId: sam, creditorId: alex };
    const writes = show({
      path: "/app/inbox",
      payments: [row],
      respond: () => {
        row.status = "CANCELLED";
        return failure(409, "SHARED_EXPENSE_STATE_CONFLICT");
      },
    });
    fireEvent.click(
      await screen.findByRole("button", { name: "Dispute payment" }),
    );
    const form = within(
      await screen.findByRole("dialog", { name: "Dispute payment" }),
    );
    const reason = form.getByRole("combobox", { name: "Dispute reason" });
    fireEvent.change(reason, { target: { value: "OTHER" } });
    const confirm = form.getByRole("button", { name: "Dispute payment" });
    fireEvent.click(confirm);
    await waitFor(() => {
      expect(
        form.getByText(/This action is no longer available/),
      ).toBeVisible();
      expect(
        form.getByRole("button", { name: "Dispute payment" }),
      ).toBeDisabled();
    });
    expect(reason).toHaveValue("OTHER");
    expect(writes).toHaveLength(1);
  });

  it("restarts pagination without an inbox page mounted", async () => {
    const reads: (string | null)[] = [];
    setTestFetch(async (input) => {
      const url = new URL((input as Request).url);
      const before = url.searchParams.get("before");
      reads.push(before);
      if (before) return failure(400, "VALIDATION_FAILED");
      return Response.json({
        items: [],
        nextCursor: reads.length === 1 ? "old.opaque" : null,
      });
    });
    const client = new QueryClient();
    const { result, unmount } = renderHook(() => useSharedExpenseInbox(), {
      wrapper: ({ children }) => (
        <QueryClientProvider client={client}>{children}</QueryClientProvider>
      ),
    });
    try {
      await waitFor(() => expect(result.current.hasNextPage).toBe(true));
      await act(async () => {
        await result.current.fetchNextPage();
      });
      await waitFor(() =>
        expect(result.current.isSuccess && !result.current.hasNextPage).toBe(
          true,
        ),
      );
      expect(reads).toEqual([null, "old.opaque", null]);
    } finally {
      unmount();
      client.clear();
    }
  });

  it("passes the opaque cursor through and restarts the inbox after a stale cursor", async () => {
    const stale = "opaque.token+segment/with=padding";
    const fresh = "fresh_token.2-04";
    const requests: (string | null)[] = [];
    const page = (description: string, nextCursor: string | null) =>
      Response.json({
        items: [
          sharedTask({
            description,
            ...(description === "Next task" && { expenseId: sam }),
          }),
        ],
        nextCursor,
      });
    show({
      path: "/app/inbox",
      inboxPage: (before) => {
        requests.push(before);
        if (before === stale)
          return failure(400, "VALIDATION_FAILED", undefined, ["before"]);
        if (before === fresh) return page("Next task", null);
        return requests.length === 1
          ? page("Old first task", stale)
          : page("Refreshed first task", fresh);
      },
    });
    await screen.findByText("Old first task");
    const more = screen.getByRole("button", { name: "Show more to-dos" });
    more.focus();
    fireEvent.click(more);
    await screen.findByText("Refreshed first task");
    const announcement = await screen.findByText("The to-do list was updated.");
    expect(announcement).toHaveAttribute("role", "status");
    expect(
      screen.getByRole("heading", { name: "Personal inbox" }),
    ).toHaveFocus();
    expect(screen.queryByText("Old first task")).not.toBeInTheDocument();
    await waitFor(() => expect(announcement).toBeEmptyDOMElement(), {
      timeout: 5000,
    });
    expect(announcement).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Show more to-dos" }));
    await screen.findByText("Next task");
    expect(
      screen.queryByText("The to-do list was updated."),
    ).not.toBeInTheDocument();
    expect(requests).toEqual([null, stale, null, fresh]);
  }, 8000);

  it.each([false, true])(
    "shows open payments at zero net and follows eligibility (%s)",
    async (canRegisterReimbursement) => {
      show({
        path: "/app/household/balances",
        balances: [
          {
            ...owed[0]!,
            netMinor: "0",
            maxPayableMinor: canRegisterReimbursement ? "250" : "0",
            canRegisterReimbursement,
            openReimbursementCount: 1,
          },
        ],
        payments: [payment],
      });
      expect(await screen.findByText("You're even")).toBeVisible();
      expect(
        screen.getByText("Payment of $2.50 awaiting confirmation"),
      ).toBeVisible();
      expect(
        screen.queryByText(/owes you \$0\.00|owe Sam \$0\.00/),
      ).not.toBeInTheDocument();
      expect(
        Boolean(screen.queryByRole("button", { name: "Record payment" })),
      ).toBe(canRegisterReimbursement);
    },
  );

  it("revalidates the membership and inbox when the window receives focus", async () => {
    show({ path: "/app/inbox", inbox: [sharedTask()] });
    await screen.findByRole("heading", { name: "Private household groceries" });
    const membershipReads = reads.filter(
      (path) => path === "/api/v1/spaces",
    ).length;
    const inboxReads = reads.filter(
      (path) => path === "/api/v1/me/shared-expense-inbox",
    ).length;
    fireEvent.focus(window);
    await waitFor(() => {
      expect(
        reads.filter((path) => path === "/api/v1/spaces").length,
      ).toBeGreaterThan(membershipReads);
      expect(
        reads.filter((path) => path === "/api/v1/me/shared-expense-inbox")
          .length,
      ).toBeGreaterThan(inboxReads);
    });
  });

  it("keeps focus in the expense list when incoming payments remain", async () => {
    const remaining = sharedTask({
      expenseId: "0193d88a-9e4b-7ade-9856-a9c7ba23e6b1",
      description: "Remaining expense",
    });
    const tasks = [sharedTask(), remaining];
    show({
      path: "/app/inbox",
      inbox: tasks,
      payments: [{ ...payment, debtorId: sam, creditorId: alex }],
      respond: () => {
        tasks.shift();
        return undefined;
      },
    });
    await screen.findByText(/Sam from personal API says they paid you/);
    fireEvent.click(
      (await screen.findAllByRole("button", { name: "Accept my share" }))[0]!,
    );
    const form = within(
      await screen.findByRole("dialog", { name: "Accept my share" }),
    );
    fireEvent.change(
      await form.findByRole("combobox", { name: "Your category" }),
      { target: { value: groceries } },
    );
    fireEvent.click(form.getByRole("button", { name: "Accept my share" }));
    const heading = await screen.findByRole("heading", {
      name: "Remaining expense",
    });
    await waitFor(() => expect(heading.closest("li")).toHaveFocus());
  });

  it("forgives a zero share without choosing or sending a category", async () => {
    const writes = show({
      path: `/app/household/expenses/${expenseId}`,
      expenses: [
        {
          ...settledExpense,
          allocations: settledExpense.allocations.map((allocation) =>
            allocation.userId === sam
              ? { ...allocation, amountMinor: "0" }
              : allocation,
          ),
        },
      ],
    });
    fireEvent.click(
      await screen.findByRole("button", { name: "Forgive share" }),
    );
    const form = within(
      await screen.findByRole("dialog", { name: "Forgive share" }),
    );
    expect(
      form.queryByRole("combobox", { name: "Your category" }),
    ).not.toBeInTheDocument();
    expect(form.queryByText(/budget/i)).not.toBeInTheDocument();
    fireEvent.click(form.getByRole("button", { name: "Forgive share" }));
    await waitFor(() =>
      expect(writes[0]?.body).toEqual({ participantId: sam }),
    );
  });

  it.each([409, 422])(
    "refreshes balances while preserving a payment conflict (%s)",
    async (status) => {
      show({
        path: "/app/household/balances",
        balances: owed,
        respond: () =>
          failure(
            status,
            status === 409 ? "OPEN_REIMBURSEMENT_LIMIT" : "INSUFFICIENT_CASH",
          ),
      });
      fireEvent.click(
        await screen.findByRole("button", { name: "Record payment" }),
      );
      const form = within(
        await screen.findByRole("dialog", { name: "Record payment" }),
      );
      await form.findByRole("option", { name: "Checking" });
      fireEvent.change(form.getByRole("combobox", { name: "Your account" }), {
        target: { value: accountId },
      });
      fireEvent.click(form.getByRole("button", { name: "Record payment" }));
      await waitFor(() =>
        expect(
          reads.filter((path) => path === root + "/shared-expenses/balances"),
        ).toHaveLength(2),
      );
      expect(
        screen.getByRole("dialog", { name: "Record payment" }),
      ).toBeVisible();
    },
  );

  it.each([
    [429, "RATE_LIMITED", /Too many attempts/],
    [503, "TRANSIENT_CONFLICT", /The information changed/],
  ] as const)(
    "waits before retrying a reimbursement after %i with the same key",
    async (status, code, label) => {
      const writes = show({
        path: "/app/household/balances",
        balances: owed,
        respond: (_, attempt) =>
          attempt === 1
            ? failure(status, code, { "Retry-After": "1" })
            : undefined,
      });
      fireEvent.click(
        await screen.findByRole("button", { name: "Record payment" }),
      );
      const form = within(
        await screen.findByRole("dialog", { name: "Record payment" }),
      );
      await form.findByRole("option", { name: "Checking" });
      fireEvent.change(form.getByRole("combobox", { name: "Your account" }), {
        target: { value: accountId },
      });
      const submit = form.getByRole("button", { name: "Record payment" });
      fireEvent.click(submit);
      expect(await form.findByRole("group", { name: label })).toHaveFocus();
      expect(submit).toBeDisabled();
      fireEvent.submit(submit.closest("form")!);
      expect(writes).toHaveLength(1);
      await waitFor(() => expect(submit).toBeEnabled(), { timeout: 3000 });
      fireEvent.click(submit);
      await waitFor(() => expect(writes).toHaveLength(2));
      expect(writes[0]?.key).toBeTruthy();
      expect(writes[1]?.key).toBe(writes[0]?.key);
    },
  );

  it("reuses an unresolved payment key across a new router and QueryClient", async () => {
    vi.stubGlobal("crypto", webcrypto);
    try {
      async function attempt() {
        const writes = show({
          path: "/app/household/balances",
          balances: owed,
          respond: () => failure(503, "NOT_READY"),
        });
        fireEvent.click(
          await screen.findByRole("button", { name: "Record payment" }),
        );
        const form = within(
          await screen.findByRole("dialog", { name: "Record payment" }),
        );
        const account = await form.findByRole("combobox", {
          name: "Your account",
        });
        await form.findByRole("option", { name: "Checking" });
        fireEvent.change(account, { target: { value: accountId } });
        fireEvent.click(form.getByRole("button", { name: "Record payment" }));
        await form.findByText(/The service is having a temporary problem/);
        return writes[0]?.key;
      }
      const first = await attempt();
      cleanup();
      expect(first).toEqual(expect.any(String));
      expect(await attempt()).toBe(first);
    } finally {
      vi.unstubAllGlobals();
    }
  });
});
