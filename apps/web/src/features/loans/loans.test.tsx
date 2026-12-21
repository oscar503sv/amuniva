import { setTestFetch } from "../movement-form/test-request";
import { watchDashboardInvalidation } from "../dashboard-invalidation.test-support";
import type { ApiSchemas } from "@amuniva/api-client";
import { createMemoryHistory } from "@tanstack/react-router";
import { renderRoute } from "../../render-route.test-support";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { messages } from "../../lib/messages";
import { makeRouter } from "../../router";
import { loanMessages } from "../../lib/catalogs/loans";

const spaceId = "personal";
const bankId = "bank";
const walletId = "wallet";
const loanId = "loan";
const debtId = "debt";
const foodId = "food";
const obligationId = "obligation-auto";
const occurrenceId = "occurrence-auto";
const base = `/api/v1/spaces/${spaceId}`;
const today = "2026-12-17";

type Account = ApiSchemas["Account"];
type Movement = ApiSchemas["Movement"];
type Obligation = ApiSchemas["Obligation"];
type ObligationOccurrence = ApiSchemas["ObligationOccurrence"];
type Loan = ApiSchemas["Loan"];
type LoanSuggestion = ApiSchemas["LoanSuggestion"];
type LoanSchedule = ApiSchemas["LoanSchedule"];

const account = (overrides: Partial<Account> = {}): Account => ({
  id: walletId,
  name: "Wallet",
  type: "CASH",
  class: "ASSET",
  status: "ACTIVE",
  balance: "200.00",
  available: "200.00",
  earmarked: "0.00",
  earmarksOverdrawn: false,
  openingBalanceEditable: false,
  currency: "USD",
  includeInOverview: true,
  creditCard: null,
  installments: null,
  paymentObligationId: null,
  createdAt: "2026-01-01T00:00:00Z",
  ...overrides,
});

const baseAccounts: Account[] = [
  account({ id: bankId, name: "Checking", type: "BANK", balance: "2000.00" }),
  account(),
  account({
    id: loanId,
    name: "Auto loan",
    type: "LOAN",
    class: "LIABILITY",
    balance: "800.00",
  }),
  account({
    id: debtId,
    name: "Friend debt",
    type: "INFORMAL_DEBT",
    class: "LIABILITY",
    balance: "100.00",
  }),
];

const loanFixture: Loan = {
  accountId: loanId,
  name: "Auto loan",
  type: "LOAN",
  currency: "USD",
  status: "ACTIVE",
  creditor: "Bank",
  originalAmount: "1000.00",
  annualRate: "12",
  termMonths: 10,
  installment: "100.00",
  paymentDay: 15,
  startDate: "2026-11-01",
  pendingBalance: "800.00",
  paidPercentage: "20.00",
  principalPaid: "200.00",
  interestPaid: "25.00",
  feesPaid: "5.00",
  remainingInstallments: 8,
  nextPaymentDate: "2026-12-15",
  suggestedInstallment: "100.00",
  updatedAt: "2026-12-17T00:00:00Z",
};

const suggestionFixture: LoanSuggestion = {
  principal: "75.00",
  interest: "20.00",
  fees: "5.00",
  total: "100.00",
};

const scheduleFixture: LoanSchedule = {
  rows: [
    {
      number: 1,
      date: "2026-12-15",
      payment: "100.00",
      principal: "75.00",
      interest: "20.00",
      fees: "5.00",
      remainingBalance: "725.00",
    },
  ],
};

const categories: ApiSchemas["Category"][] = [
  { id: foodId, name: "Food", kind: "EXPENSE", active: true },
];

function obligation(overrides: Partial<Obligation> = {}): Obligation {
  return {
    id: obligationId,
    name: "Auto loan",
    currency: "USD",
    expectedAmount: "100.00",
    categoryId: foodId,
    suggestedAccountId: bankId,
    loanAccountId: loanId,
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
  overrides: Partial<ObligationOccurrence> = {},
): ObligationOccurrence {
  return {
    id: occurrenceId,
    obligationId,
    dueDate: today,
    expectedAmount: "100.00",
    currency: "USD",
    status: "PENDING",
    transactionId: null,
    paidAmount: null,
    paidAt: null,
    loanAccountId: loanId,
    cardAccountId: null,
    cardInstallmentsDue: null,
    ...overrides,
  };
}

function movement(
  id: string,
  type: Movement["type"],
  amount: string,
  overrides: Partial<Movement> = {},
): Movement {
  return {
    id,
    type,
    accountId: bankId,
    counterAccountId: loanId,
    categoryId: null,
    amount,
    currency: "USD",
    effectiveDate: "2026-12-15",
    description: null,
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

type ShowOptions = {
  path?: string;
  locale?: "es" | "en";
  accounts?: Account[];
  loan?: Loan;
  suggestion?: LoanSuggestion;
  schedule?: LoanSchedule;
  categories?: ApiSchemas["Category"][];
  obligations?: Obligation[];
  occurrences?: ObligationOccurrence[];
  transactions?: Movement[];
  hideAmounts?: boolean;
  read?: (call: Call) => Response | Promise<Response> | undefined;
  write?: (call: Call) => Response | Promise<Response> | undefined;
};

async function show(options: ShowOptions = {}) {
  const state = {
    accounts: (options.accounts ?? baseAccounts).map((item) => ({ ...item })),
    obligations: (options.obligations ?? []).map((item) => ({ ...item })),
    occurrences: (options.occurrences ?? []).map((item) => ({ ...item })),
    transactions: (options.transactions ?? []).map((item) => ({ ...item })),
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
    const override =
      call.method === "GET" ? options.read?.(call) : options.write?.(call);
    if (override) return override;

    if (call.method === "GET") {
      switch (call.path) {
        case "/api/v1/auth/session":
          return Response.json({ userId: "owner" });
        case "/api/v1/me/profile":
          return Response.json({
            email: "test@example.test",
            displayName: "Ada",
            preferredLocale: options.locale ?? "en",
            timeZone: "America/El_Salvador",
            remindersEnabled: true,
            emailVerified: true,
            hideAmountsByDefault: options.hideAmounts ?? false,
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
        case base + "/accounts": {
          const status = call.query.status;
          const accounts = state.accounts.filter(
            (item) => !status || status === "ALL" || item.status === status,
          );
          return Response.json({ accounts });
        }
        case `${base}/accounts/${debtId}/loan`:
        case `${base}/accounts/${loanId}/loan`:
          return Response.json(options.loan ?? loanFixture);
        case `${base}/accounts/${loanId}/loan/suggestion`:
          return Response.json(options.suggestion ?? suggestionFixture);
        case `${base}/accounts/${loanId}/loan/schedule`:
          return Response.json(options.schedule ?? scheduleFixture);
        case base + "/categories": {
          const kind = call.query.kind;
          return Response.json({
            categories: (options.categories ?? categories).filter(
              (category) => !kind || category.kind === kind,
            ),
          });
        }
        case base + "/obligations/" + obligationId:
          return Response.json(obligation());
        case base + "/obligations":
          return Response.json({
            obligations: state.obligations,
            nextCursor: null,
          });
        case base + "/obligation-occurrences/summary":
          return Response.json({
            month: [
              { currency: "USD", pendingMinor: "10000", pendingCount: 1 },
            ],
            overdueCount: 0,
          });
        case base + "/obligation-occurrences": {
          const items = state.occurrences.filter(
            (item) =>
              item.dueDate >= call.query.from! &&
              item.dueDate <= call.query.to! &&
              (!call.query.status || item.status === call.query.status),
          );
          return Response.json({ occurrences: items, nextCursor: null });
        }
        case base + "/transactions":
          return Response.json({
            transactions: state.transactions,
            nextCursor: null,
          });
        case base + "/reminders":
          return Response.json({
            reminders: [],
            count: 0,
            nextCursor: null,
          });
        default: {
          const accountPrefix = `${base}/accounts/`;
          if (call.path.startsWith(accountPrefix)) {
            const id = call.path.slice(accountPrefix.length);
            const found = state.accounts.find((item) => item.id === id);
            if (found) return Response.json(found);
            return failure(404, "NOT_FOUND");
          }
          const transactionPrefix = `${base}/transactions/`;
          if (call.path.startsWith(transactionPrefix)) {
            const id = call.path.slice(transactionPrefix.length);
            const found = state.transactions.find((item) => item.id === id);
            if (found) return Response.json(found);
            return failure(404, "NOT_FOUND");
          }
          throw new Error(`Unexpected GET ${call.path}`);
        }
      }
    }
    throw new Error(`Unexpected ${call.method} ${call.path}`);
  });

  const router = makeRouter(
    options.locale ?? "en",
    createMemoryHistory({ initialEntries: [options.path ?? "/app/accounts"] }),
  );
  await renderRoute(router);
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

function createdLoanAccount(): Account {
  return account({
    id: "loan-new",
    name: "Auto loan",
    type: "LOAN",
    class: "LIABILITY",
    balance: "0.00",
  });
}

it("registers loan messages in both locales", () => {
  expect(Object.keys(loanMessages.es).sort()).toEqual(
    Object.keys(loanMessages.en).sort(),
  );
  expect(Object.keys(messages.en).sort()).toEqual(
    Object.keys(messages.es).sort(),
  );
  for (const [key, value] of Object.entries(loanMessages.es)) {
    expect(messages.es[key as keyof typeof loanMessages.es]).toBe(value);
    expect(messages.en[key as keyof typeof loanMessages.en]).toBe(
      loanMessages.en[key as keyof typeof loanMessages.en],
    );
    expect(value.trim()).not.toBe("");
  }
  for (const value of Object.values(loanMessages.en)) {
    expect(value.trim()).not.toBe("");
  }
});

it("creates a LOAN account, validates future disbursement dates, and retries the linked obligation without undoing the account", async () => {
  let obligationAttempts = 0;
  const { calls } = await show({
    path: "/app/accounts",
    write: (call) => {
      if (call.method === "POST" && call.path === `${base}/accounts`) {
        return Response.json(createdLoanAccount(), { status: 201 });
      }
      if (call.method === "POST" && call.path === `${base}/obligations`) {
        obligationAttempts++;
        if (obligationAttempts === 1)
          return failure(503, "SERVICE_UNAVAILABLE");
        return Response.json(
          obligation({ id: "obligation-new", loanAccountId: "loan-new" }),
          { status: 201 },
        );
      }
      return undefined;
    },
  });
  fireEvent.click(
    await screen.findByRole("button", { name: "Create account" }),
  );
  const dialog = within(screen.getByRole("dialog", { name: "Create account" }));
  fireEvent.change(dialog.getByLabelText("Name"), {
    target: { value: "Auto loan" },
  });
  fireEvent.change(dialog.getByLabelText("Account type"), {
    target: { value: "LOAN" },
  });
  expect(
    dialog.getByRole("radio", { name: "The money went into an account" }),
  ).toBeChecked();

  fireEvent.click(dialog.getByRole("button", { name: "Create account" }));
  expect(
    await dialog.findByText("Enter a creditor of 1 to 120 graphic characters."),
  ).toBeVisible();
  expect(
    dialog.getByText("Enter an original amount greater than zero."),
  ).toBeVisible();
  expect(calls.some((call) => call.method === "POST")).toBe(false);
  expect(dialog.getByLabelText("Creditor")).toHaveFocus();

  fireEvent.change(dialog.getByLabelText("Creditor"), {
    target: { value: "Bank" },
  });
  fireEvent.change(dialog.getByLabelText("Original amount (USD)"), {
    target: { value: "1000" },
  });
  fireEvent.change(dialog.getByLabelText("Annual rate (%)"), {
    target: { value: "12" },
  });
  fireEvent.change(dialog.getByLabelText("Term (months)"), {
    target: { value: "12" },
  });
  fireEvent.change(dialog.getByLabelText("Installment (USD)"), {
    target: { value: "100" },
  });
  fireEvent.change(dialog.getByLabelText("Payment day"), {
    target: { value: "15" },
  });
  fireEvent.change(dialog.getByLabelText("Account that received the money"), {
    target: { value: bankId },
  });
  expect(
    dialog.getByRole("checkbox", {
      name: "Create monthly obligation with the installment",
    }),
  ).toBeChecked();

  const startDate = dialog.getByLabelText("Start date");
  fireEvent.change(startDate, { target: { value: "2026-12-18" } });
  fireEvent.click(dialog.getByRole("button", { name: "Create account" }));
  expect(
    await dialog.findByText(
      "The start date can't be later than today when the money went into an account.",
    ),
  ).toBeVisible();
  expect(startDate).toHaveAttribute("aria-invalid", "true");
  expect(calls.some((call) => call.method === "POST")).toBe(false);

  fireEvent.change(startDate, { target: { value: today } });
  fireEvent.click(dialog.getByRole("button", { name: "Create account" }));
  expect(
    await dialog.findByText(
      /The account was created, but the monthly obligation couldn't be created\./,
    ),
  ).toBeVisible();

  const accountCall = calls.find(
    (call) => call.method === "POST" && call.path === `${base}/accounts`,
  );
  expect(accountCall?.body).toMatchObject({
    name: "Auto loan",
    type: "LOAN",
    openingBalance: "0",
    includeInOverview: true,
    loan: {
      creditor: "Bank",
      originalAmount: "1000.00",
      annualRate: "12",
      termMonths: 12,
      installment: "100.00",
      paymentDay: 15,
      startDate: today,
      disbursementAccountId: bankId,
    },
  });
  const obligationCalls = () =>
    calls.filter(
      (call) => call.method === "POST" && call.path === `${base}/obligations`,
    );
  const attempted = obligationCalls();
  expect(attempted).toHaveLength(1);
  expect(attempted[0]?.body).toEqual({
    name: "Auto loan",
    expectedAmount: "100.00",
    categoryId: null,
    suggestedAccountId: null,
    loanAccountId: "loan-new",
    recurrence: { frequency: "MONTHLY", interval: 1, dayOfMonth: 15 },
    startDate: today,
    endDate: null,
    status: "ACTIVE",
    reminderEnabled: false,
    reminderDays: null,
  });
  expect(attempted[0]?.key).toMatch(/^[0-9a-f-]{36}$/);

  const retry = dialog.getByRole("button", { name: "Retry obligation" });
  fireEvent.click(retry);
  fireEvent.click(retry);
  fireEvent.click(dialog.getByRole("button", { name: "Close" }));
  expect(retry).toBeVisible();
  expect(await screen.findByText("Account saved.")).toBeVisible();
  await waitFor(() =>
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
  );
  const retried = obligationCalls();
  expect(retried).toHaveLength(2);
  expect(retried[1]?.body).toEqual(retried[0]?.body);
  expect(retried[1]?.key).toBe(retried[0]?.key);
  expect(
    calls.filter(
      (call) => call.method === "POST" && call.path === `${base}/accounts`,
    ),
  ).toHaveLength(1);
});

it("shows loan progress and schedule lazily, and records a payment prefilled from the suggestion", async () => {
  const { calls, router } = await show({
    path: `/app/accounts/${loanId}`,
    write: (call) => {
      if (
        call.method === "POST" &&
        call.path === `${base}/accounts/${loanId}/loan/payments`
      ) {
        return Response.json(
          movement("payment-new", "LOAN_PAYMENT", "105.00"),
          { status: 201 },
        );
      }
      return undefined;
    },
  });
  expect(
    await screen.findByRole("heading", { name: "Auto loan", level: 1 }),
  ).toBeVisible();
  expect(await screen.findByText("$800.00")).toBeVisible();
  expect(screen.getByText("20.00% paid")).toBeVisible();
  const progress = screen.getByRole("progressbar", {
    name: "Payment progress",
  });
  expect(progress).toHaveAttribute("aria-valuetext", "20.00% paid");
  expect(screen.getByRole("heading", { name: "Paid to date" })).toBeVisible();
  expect(screen.getByText("$200.00")).toBeVisible();
  expect(screen.getByText("$25.00")).toBeVisible();
  expect(screen.getByText("$5.00")).toBeVisible();
  expect(screen.getByText("Dec 15, 2026")).toBeVisible();
  expect(screen.getByRole("button", { name: "More actions" })).toBeVisible();
  expect(screen.getByRole("link", { name: /Record charge/ })).toHaveAttribute(
    "href",
    `/app/movements/new?type=EXPENSE&accountId=${loanId}`,
  );
  expect(calls.some((call) => call.path.endsWith("/loan/schedule"))).toBe(
    false,
  );

  fireEvent.click(screen.getByText("Amortization schedule"));
  expect(
    await screen.findByText("Estimate; it doesn't affect your balances."),
  ).toBeVisible();
  await waitFor(() =>
    expect(calls.some((call) => call.path.endsWith("/loan/schedule"))).toBe(
      true,
    ),
  );
  expect(await screen.findByText("$725.00")).toBeVisible();

  const expectInvalidation = watchDashboardInvalidation(
    router.options.context.queryClient,
    spaceId,
  );
  fireEvent.click(screen.getByRole("button", { name: "Record payment" }));
  const dialog = within(
    screen.getByRole("dialog", { name: "Record loan payment" }),
  );
  expect(dialog.getByText("My space · Private")).toBeVisible();
  await waitFor(() =>
    expect(dialog.getByLabelText("Principal")).toHaveValue("75.00"),
  );
  expect(dialog.getByLabelText("Interest")).toHaveValue("20.00");
  expect(dialog.getByLabelText("Fees")).toHaveValue("5.00");
  expect(dialog.getByText("$100.00")).toBeVisible();
  expect(
    dialog.getByText("Only interest and fees count toward your budget."),
  ).toBeVisible();

  fireEvent.change(dialog.getByLabelText("Paying account"), {
    target: { value: bankId },
  });
  fireEvent.change(
    dialog.getByLabelText("Interest and fees category (optional)"),
    { target: { value: foodId } },
  );
  fireEvent.change(dialog.getByLabelText("Description (optional)"), {
    target: { value: "December installment" },
  });
  fireEvent.change(dialog.getByLabelText("Principal"), {
    target: { value: "80" },
  });
  expect(dialog.getByText("$105.00")).toBeVisible();

  for (const label of ["Principal", "Interest", "Fees"]) {
    fireEvent.change(dialog.getByLabelText(label), {
      target: { value: "0" },
    });
  }
  fireEvent.click(dialog.getByRole("button", { name: "Record payment" }));
  expect(
    await dialog.findByText(
      "The total must be greater than zero and within the allowed limit.",
    ),
  ).toBeVisible();
  expect(calls.some((call) => call.method === "POST")).toBe(false);

  fireEvent.change(dialog.getByLabelText("Principal"), {
    target: { value: "80" },
  });
  fireEvent.change(dialog.getByLabelText("Interest"), {
    target: { value: "20" },
  });
  fireEvent.change(dialog.getByLabelText("Fees"), {
    target: { value: "5" },
  });
  fireEvent.click(dialog.getByRole("button", { name: "Record payment" }));
  expect(await screen.findByText("Loan payment recorded.")).toBeVisible();
  await expectInvalidation();
  const payment = calls.find(
    (call) =>
      call.method === "POST" &&
      call.path === `${base}/accounts/${loanId}/loan/payments`,
  );
  expect(payment?.body).toEqual({
    accountId: bankId,
    principal: "80.00",
    interest: "20.00",
    fees: "5.00",
    categoryId: foodId,
    effectiveDate: today,
    description: "December installment",
  });
  expect(payment?.key).toMatch(/^[0-9a-f-]{36}$/);
});

it("creates an existing informal debt from its opening balance", async () => {
  const { calls } = await show({
    path: "/app/accounts",
    write: (call) => {
      if (call.method === "POST" && call.path === `${base}/accounts`) {
        return Response.json(
          account({
            id: "debt-new",
            name: "Friend",
            type: "INFORMAL_DEBT",
            class: "LIABILITY",
            balance: "150.50",
          }),
          { status: 201 },
        );
      }
      return undefined;
    },
  });
  fireEvent.click(
    await screen.findByRole("button", { name: "Create account" }),
  );
  const dialog = within(screen.getByRole("dialog", { name: "Create account" }));
  fireEvent.change(dialog.getByLabelText("Name"), {
    target: { value: "Friend" },
  });
  fireEvent.change(dialog.getByLabelText("Account type"), {
    target: { value: "INFORMAL_DEBT" },
  });
  fireEvent.click(
    dialog.getByRole("radio", { name: "I already have this debt" }),
  );
  fireEvent.change(dialog.getByLabelText("Creditor"), {
    target: { value: "Ana" },
  });
  fireEvent.change(dialog.getByLabelText("Original amount (USD)"), {
    target: { value: "500" },
  });
  fireEvent.change(dialog.getByLabelText("Current outstanding balance (USD)"), {
    target: { value: "150.50" },
  });
  fireEvent.click(dialog.getByRole("button", { name: "Create account" }));
  expect(await screen.findByText("Account saved.")).toBeVisible();
  const create = calls.find(
    (call) => call.method === "POST" && call.path === `${base}/accounts`,
  );
  expect(create?.body).toMatchObject({
    name: "Friend",
    type: "INFORMAL_DEBT",
    openingBalance: "150.50",
    includeInOverview: true,
    loan: {
      creditor: "Ana",
      originalAmount: "500.00",
      startDate: today,
    },
  });
  const body = create?.body as ApiSchemas["CreateAccountRequest"];
  expect(body.loan).not.toHaveProperty("annualRate");
  expect(body.loan).not.toHaveProperty("termMonths");
  expect(body.loan).not.toHaveProperty("installment");
  expect(body.loan).not.toHaveProperty("paymentDay");
  expect(body.loan).not.toHaveProperty("disbursementAccountId");
  expect(calls.some((call) => call.path === `${base}/obligations`)).toBe(false);
});

function openAdditionalDisbursement() {
  expect(screen.queryByRole("button", { name: /disbursement/i })).toBeNull();
  const more = screen.getByRole("button", { name: "More actions" });
  fireEvent.click(more);
  fireEvent.click(
    screen.getByRole("menuitem", { name: "Record additional disbursement" }),
  );
  return more;
}

function fillDisbursement(amount: string) {
  const dialog = within(
    screen.getByRole("dialog", { name: "Record disbursement" }),
  );
  fireEvent.change(dialog.getByLabelText("Account that receives the money"), {
    target: { value: bankId },
  });
  fireEvent.change(dialog.getByLabelText("Amount (USD)"), {
    target: { value: amount },
  });
  return dialog;
}

it.each(["0.00", "-0.01"])(
  "keeps disbursement outside the menu for a balance of %s",
  async (pendingBalance) => {
    await show({
      path: `/app/accounts/${loanId}`,
      loan: { ...loanFixture, pendingBalance },
    });
    expect(
      await screen.findByRole("button", { name: "Record disbursement" }),
    ).toBeEnabled();
    fireEvent.click(screen.getByRole("button", { name: "More actions" }));
    expect(
      screen.queryByRole("menuitem", { name: /disbursement/i }),
    ).toBeNull();
  },
);

it("disables additional disbursements on archived loans and skips them with the keyboard", async () => {
  await show({
    path: `/app/accounts/${loanId}`,
    accounts: baseAccounts.map((item) =>
      item.id === loanId ? { ...item, status: "ARCHIVED" } : item,
    ),
    loan: { ...loanFixture, status: "ARCHIVED" },
  });
  fireEvent.keyDown(
    await screen.findByRole("button", { name: "More actions" }),
    { key: "ArrowDown" },
  );
  expect(
    screen.getByRole("menuitem", { name: "Record additional disbursement" }),
  ).toBeDisabled();
  expect(screen.getByRole("menuitem", { name: "Edit account" })).toHaveFocus();
});

it("labels paid totals and warns only above the original loan amount for valid disbursements", async () => {
  await show({ path: `/app/accounts/${loanId}`, locale: "es" });
  const heading = await screen.findByRole("heading", {
    name: "Pagado hasta hoy",
  });
  expect(heading).toBeVisible();
  expect(screen.getByText("Capital").closest("dl")).toHaveAccessibleName(
    "Pagado hasta hoy",
  );
  fireEvent.click(screen.getByRole("button", { name: "Más acciones" }));
  fireEvent.click(
    screen.getByRole("menuitem", { name: "Registrar desembolso adicional" }),
  );
  const dialog = within(
    screen.getByRole("dialog", { name: "Registrar desembolso" }),
  );
  const input = dialog.getByLabelText("Importe (USD)");
  const warning =
    "Esto aumenta tu deuda por encima del monto original. Si el banco cambió la cuota o el plazo, actualiza los datos del préstamo.";
  for (const value of [
    "200.00",
    "200,01",
    "200.01x",
    "0",
    "-1",
    "1000000000001",
    "",
  ]) {
    fireEvent.change(input, { target: { value } });
    if (value === "200,01") {
      expect(dialog.getByText(warning)).toBeVisible();
      expect(dialog.getByText(warning).closest("[aria-live]")).toHaveAttribute(
        "aria-live",
        "polite",
      );
    } else {
      expect(dialog.queryByText(warning)).toBeNull();
    }
  }
});

it.each(["success", "failure"])(
  "offers editing and restores focus on cancel after an excess disbursement and a balance refresh %s",
  async (refresh) => {
    const loan = { ...loanFixture };
    const detailPath = `${base}/accounts/${loanId}/loan`;
    const { calls } = await show({
      path: `/app/accounts/${loanId}`,
      loan,
      read: (call) => {
        if (
          refresh === "failure" &&
          loan.pendingBalance === "1000.01" &&
          call.path === detailPath
        ) {
          return failure(503, "TRANSIENT_CONFLICT");
        }
      },
      write: (call) => {
        if (
          call.method === "POST" &&
          call.path.endsWith("/loan/disbursements")
        ) {
          loan.pendingBalance = "1000.01";
          return Response.json(
            movement("additional", "LOAN_DISBURSEMENT", "200.01"),
            { status: 201 },
          );
        }
      },
    });
    await screen.findByText("$800.00");
    openAdditionalDisbursement();
    const dialog = fillDisbursement("200.01");
    expect(dialog.getByRole("heading")).toHaveFocus();
    expect(dialog.getByText(/This will increase your debt/)).toBeVisible();
    fireEvent.click(
      dialog.getByRole("button", { name: "Record disbursement" }),
    );
    const suggestion = await screen.findByText(
      /Disbursement recorded. If your bank changed/,
    );
    expect(
      calls.filter((call) => call.method === "GET" && call.path === detailPath),
    ).toHaveLength(2);
    await waitFor(() => expect(suggestion).toHaveFocus());
    const edit = within(
      screen.getByRole("group", { name: /Disbursement recorded/ }),
    ).getByRole("button", { name: "Edit details" });
    edit.focus();
    fireEvent.click(edit);
    const editor = within(
      screen.getByRole("dialog", { name: "Edit loan details" }),
    );
    expect(editor.getByRole("heading")).toHaveFocus();
    expect(editor.getByLabelText("Original amount (USD)")).toHaveValue(
      "1000.00",
    );
    fireEvent.click(editor.getByRole("button", { name: "Cancel" }));
    expect(edit).toHaveFocus();
    expect(
      calls.filter((call) => call.method !== "GET").map((call) => call.method),
    ).toEqual(["POST"]);
  },
);

it("retries the same disbursement once and uses the refreshed balance after a concurrent payment", async () => {
  const loan = { ...loanFixture, pendingBalance: "0.00" };
  const keys: (string | null)[] = [];
  await show({
    path: `/app/accounts/${loanId}`,
    loan,
    write: (call) => {
      if (call.method === "POST" && call.path.endsWith("/loan/disbursements")) {
        keys.push(call.key);
        if (keys.length === 1) return failure(503, "TRANSIENT_CONFLICT");
        loan.pendingBalance = "1000.00";
        return Response.json(
          movement("first", "LOAN_DISBURSEMENT", "1000.01"),
          { status: 201 },
        );
      }
    },
  });
  const opener = await screen.findByRole("button", {
    name: "Record disbursement",
  });
  opener.focus();
  fireEvent.click(opener);
  const dialog = fillDisbursement("1000.01");
  expect(dialog.getByText(/This will increase your debt/)).toBeVisible();
  const submit = dialog.getByRole("button", { name: "Record disbursement" });
  fireEvent.click(submit);
  fireEvent.click(submit);
  const retry = await dialog.findByRole("button", { name: "Try again" });
  expect(keys).toHaveLength(1);
  expect(keys[0]).toBeTruthy();
  fireEvent.click(retry);
  const success = await screen.findByText("Disbursement recorded.");
  await waitFor(() => expect(success).toHaveFocus());
  expect(keys).toEqual([keys[0], keys[0]]);
  expect(screen.queryByText(/If your bank changed/)).toBeNull();
  expect(opener).not.toBeInTheDocument();
  const more = openAdditionalDisbursement();
  fireEvent.click(
    within(screen.getByRole("dialog")).getByRole("button", { name: "Cancel" }),
  );
  expect(more).toHaveFocus();
});

it("allows additional informal debt without the bank warning or edit suggestion", async () => {
  const loan: Loan = {
    ...loanFixture,
    accountId: debtId,
    type: "INFORMAL_DEBT",
    pendingBalance: "100.00",
    originalAmount: "100.00",
  };
  await show({
    path: `/app/accounts/${debtId}`,
    loan,
    write: (call) => {
      if (call.method === "POST" && call.path.endsWith("/loan/disbursements")) {
        loan.pendingBalance = "101.00";
        return Response.json(
          movement("additional", "LOAN_DISBURSEMENT", "1.00", {
            counterAccountId: debtId,
          }),
          { status: 201 },
        );
      }
    },
  });
  await screen.findByRole("button", { name: "Record payment" });
  const more = openAdditionalDisbursement();
  const dialog = fillDisbursement("1");
  expect(dialog.queryByText(/This will increase your debt/)).toBeNull();
  fireEvent.click(dialog.getByRole("button", { name: "Record disbursement" }));
  expect(await screen.findByText("Disbursement recorded.")).toBeVisible();
  await waitFor(() => expect(more).toHaveFocus());
  expect(screen.queryByText(/If your bank changed/)).toBeNull();
  expect(screen.getAllByRole("button", { name: "Edit details" })).toHaveLength(
    1,
  );
});

it("updates loan details and records a disbursement", async () => {
  const { calls } = await show({
    path: `/app/accounts/${loanId}`,
    write: (call) => {
      if (
        call.method === "POST" &&
        call.path === `${base}/accounts/${loanId}/loan/disbursements`
      ) {
        return Response.json(
          movement("disbursement-one", "LOAN_DISBURSEMENT", "50.00", {
            accountId: bankId,
            counterAccountId: loanId,
          }),
          { status: 201 },
        );
      }
      if (
        call.method === "PATCH" &&
        call.path === `${base}/accounts/${loanId}/loan`
      ) {
        return Response.json({ ...loanFixture, creditor: "Credit union" });
      }
      return undefined;
    },
  });
  expect(await screen.findByText("$800.00")).toBeVisible();
  openAdditionalDisbursement();
  const disbursementDialog = fillDisbursement("50");
  expect(disbursementDialog.getByText("My space · Private")).toBeVisible();
  fireEvent.click(
    disbursementDialog.getByRole("button", {
      name: "Record disbursement",
    }),
  );
  expect(await screen.findByText("Disbursement recorded.")).toBeVisible();
  const disbursement = calls.find(
    (call) =>
      call.method === "POST" &&
      call.path === `${base}/accounts/${loanId}/loan/disbursements`,
  );
  expect(disbursement?.body).toEqual({
    accountId: bankId,
    amount: "50.00",
    effectiveDate: today,
  });
  expect(disbursement?.key).toMatch(/^[0-9a-f-]{36}$/);

  fireEvent.click(screen.getByRole("button", { name: "Edit details" }));
  const editDialog = within(
    screen.getByRole("dialog", { name: "Edit loan details" }),
  );
  expect(editDialog.getByLabelText("Creditor")).toHaveValue("Bank");
  fireEvent.change(editDialog.getByLabelText("Creditor"), {
    target: { value: "Credit union" },
  });
  fireEvent.click(editDialog.getByRole("button", { name: "Save" }));
  expect(await screen.findByText("Loan details updated.")).toBeVisible();
  const patch = calls.find(
    (call) =>
      call.method === "PATCH" &&
      call.path === `${base}/accounts/${loanId}/loan`,
  );
  expect(patch?.body).toEqual({ creditor: "Credit union" });
});

it("masks loan balances, paid totals, and schedule amounts when amounts are hidden", async () => {
  await show({ path: `/app/accounts/${loanId}` });
  expect(await screen.findByText("$800.00")).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Hide amounts" }));
  expect(screen.queryByText("$800.00")).not.toBeInTheDocument();
  expect(screen.getAllByText("Amount hidden").length).toBeGreaterThan(0);
  expect(document.body).not.toHaveTextContent("800.00");
  expect(document.body).not.toHaveTextContent("200.00");
  expect(document.body).not.toHaveTextContent("20.00% paid");
  expect(screen.queryByRole("progressbar")).toBeNull();
  expect(document.querySelector("[stroke-dasharray]")).toBeNull();
});

it("pays a loan-linked occurrence through the loan-payment endpoint with a prefilled breakdown", async () => {
  const loanOccurrence = occurrence();
  const { calls } = await show({
    path: "/app/payments",
    obligations: [obligation()],
    occurrences: [loanOccurrence],
    write: (call) => {
      if (
        call.method === "POST" &&
        call.path ===
          `${base}/obligation-occurrences/${loanOccurrence.id}/loan-payment`
      ) {
        return new Response(null, { status: 204 });
      }
      return undefined;
    },
  });
  fireEvent.click(
    await screen.findByRole("button", { name: "Pay · Auto loan" }),
  );
  const dialog = within(
    await screen.findByRole("dialog", { name: "Pay · Auto loan" }),
  );
  expect(dialog.getByLabelText("Paying account")).toHaveValue(bankId);
  await waitFor(() =>
    expect(dialog.getByLabelText("Principal")).toHaveValue("75.00"),
  );
  expect(dialog.getByLabelText("Interest")).toHaveValue("20.00");
  expect(dialog.getByLabelText("Fees")).toHaveValue("5.00");
  expect(
    dialog.getByLabelText("Interest and fees category (optional)"),
  ).toBeVisible();
  fireEvent.click(dialog.getByRole("button", { name: "Record payment" }));
  expect(await screen.findByText("Payment recorded.")).toBeVisible();
  const payment = calls.find(
    (call) =>
      call.method === "POST" &&
      call.path ===
        `${base}/obligation-occurrences/${loanOccurrence.id}/loan-payment`,
  );
  expect(payment?.body).toEqual({
    accountId: bankId,
    principal: "75.00",
    interest: "20.00",
    fees: "5.00",
    effectiveDate: today,
  });
  expect(payment?.key).toMatch(/^[0-9a-f-]{36}$/);
  expect(calls.some((call) => call.path.endsWith("/pay"))).toBe(false);
});

it("submits the private loan suggestion untouched and retries with the same breakdown and key", async () => {
  const loanOccurrence = occurrence();
  const endpoint = `${base}/obligation-occurrences/${loanOccurrence.id}/loan-payment`;
  const attempts: Call[] = [];
  const suggestion = {
    principal: "72.41",
    interest: "21.36",
    fees: "5.83",
    total: "99.60",
  };
  await show({
    path: "/app/payments",
    hideAmounts: true,
    suggestion,
    obligations: [obligation()],
    occurrences: [loanOccurrence],
    write: (call) => {
      if (call.method !== "POST" || call.path !== endpoint) return;
      attempts.push(call);
      return attempts.length === 1
        ? failure(503, "TRANSIENT_CONFLICT")
        : new Response(null, { status: 204 });
    },
  });
  fireEvent.click(
    await screen.findByRole("button", { name: "Pay · Auto loan" }),
  );
  const modal = await screen.findByRole("dialog", { name: "Pay · Auto loan" });
  const dialog = within(modal);
  await waitFor(() =>
    expect(dialog.getAllByPlaceholderText("Amount hidden")).toHaveLength(3),
  );
  for (const name of ["Principal", "Interest", "Fees"]) {
    const input = dialog.getByRole("textbox", { name });
    expect(input).toHaveValue("");
    expect(input).toHaveAttribute("inputmode", "decimal");
  }
  const expectPrivate = () => {
    for (const amount of Object.values(suggestion))
      expect(modal.innerHTML).not.toContain(amount);
  };
  expectPrivate();
  fireEvent.click(dialog.getByRole("button", { name: "Record payment" }));
  const retry = await dialog.findByRole("button", { name: "Try again" });
  expectPrivate();
  expect(attempts).toHaveLength(1);
  expect(attempts[0]?.body).toEqual({
    accountId: bankId,
    principal: suggestion.principal,
    interest: suggestion.interest,
    fees: suggestion.fees,
    effectiveDate: today,
  });
  expect(attempts[0]?.key).toMatch(/^[0-9a-f-]{36}$/);
  fireEvent.click(retry);
  expect(await screen.findByText("Payment recorded.")).toBeVisible();
  expect(attempts).toHaveLength(2);
  expect(attempts[1]?.body).toEqual(attempts[0]?.body);
  expect(attempts[1]?.key).toBe(attempts[0]?.key);
});

it("links a loan account when creating an obligation and keeps loans out of the suggested account selector", async () => {
  const { calls } = await show({
    path: "/app/payments?tab=obligations",
    obligations: [],
    write: (call) => {
      if (call.method === "POST" && call.path === `${base}/obligations`) {
        const body = call.body as ApiSchemas["CreateObligationRequest"];
        return Response.json(
          obligation({
            id: "obligation-new",
            name: body.name,
            expectedAmount: body.expectedAmount,
            loanAccountId: body.loanAccountId ?? null,
            cardAccountId: body.cardAccountId ?? null,
            recurrence: body.recurrence,
            startDate: body.startDate,
            categoryId: body.categoryId ?? null,
            suggestedAccountId: body.suggestedAccountId ?? null,
            status: "ACTIVE",
            reminderEnabled: body.reminderEnabled ?? false,
            reminderDays: body.reminderDays ?? null,
          }),
          { status: 201 },
        );
      }
      return undefined;
    },
  });
  fireEvent.click(
    await screen.findByRole("button", { name: "New obligation" }),
  );
  const dialog = within(screen.getByRole("dialog", { name: "New obligation" }));
  const suggested = dialog.getByLabelText("Suggested account (optional)");
  expect(
    within(suggested).queryByRole("option", { name: "Auto loan" }),
  ).not.toBeInTheDocument();
  expect(
    within(suggested).queryByRole("option", { name: "Friend debt" }),
  ).not.toBeInTheDocument();
  const linkedLoan = dialog.getByLabelText("Linked loan (optional)");
  expect(
    within(linkedLoan).getByRole("option", { name: "Auto loan" }),
  ).toBeInTheDocument();

  fireEvent.change(dialog.getByLabelText("Name"), {
    target: { value: "Car payment" },
  });
  fireEvent.change(dialog.getByLabelText("Expected amount (USD)"), {
    target: { value: "100" },
  });
  fireEvent.change(linkedLoan, { target: { value: loanId } });
  fireEvent.click(dialog.getByRole("button", { name: "Save obligation" }));
  expect(await screen.findByText("Obligation saved.")).toBeVisible();
  const create = calls.find(
    (call) => call.method === "POST" && call.path === `${base}/obligations`,
  );
  expect(create?.body).toMatchObject({
    name: "Car payment",
    expectedAmount: "100.00",
    loanAccountId: loanId,
    suggestedAccountId: null,
  });
});

it("offers loan payments as movements to link to an obligation", async () => {
  const loanOccurrence = occurrence();
  const loanPayment = movement("loan-payment-one", "LOAN_PAYMENT", "100.00", {
    description: "Loan installment",
    loanPayment: {
      principal: "75.00",
      interest: "20.00",
      fees: "5.00",
      categoryId: foodId,
    },
  });
  const { calls } = await show({
    path: "/app/payments",
    obligations: [obligation()],
    occurrences: [loanOccurrence],
    transactions: [loanPayment],
    write: (call) => {
      if (
        call.method === "POST" &&
        call.path === `${base}/obligation-occurrences/${loanOccurrence.id}/link`
      ) {
        return new Response(null, { status: 204 });
      }
      return undefined;
    },
  });
  fireEvent.click(
    await screen.findByRole("button", { name: "Link movement · Auto loan" }),
  );
  const dialog = within(
    await screen.findByRole("dialog", { name: "Link movement · Auto loan" }),
  );
  const row = await dialog.findByRole("button", {
    name: /Loan installment/,
  });
  expect(row).toHaveTextContent("Food");
  expect(
    calls.find(
      (call) => call.method === "GET" && call.path === `${base}/transactions`,
    )?.query.type,
  ).toBe("LOAN_PAYMENT");
  fireEvent.click(row);
  fireEvent.click(dialog.getByRole("button", { name: "Link movement" }));
  expect(await screen.findByText("Movement linked.")).toBeVisible();
  const link = calls.find(
    (call) =>
      call.method === "POST" &&
      call.path === `${base}/obligation-occurrences/${loanOccurrence.id}/link`,
  );
  expect(link?.body).toEqual({ transactionId: "loan-payment-one" });
});

it("shows loan payment breakdowns in activity and renders reversal adjustments with opposite signs", async () => {
  const detail = {
    principal: "75.00",
    interest: "20.00",
    fees: "5.00",
    categoryId: foodId,
  };
  const payment = movement("loan-payment-one", "LOAN_PAYMENT", "100.00", {
    loanPayment: detail,
  });
  const reversal = movement("loan-reversal-one", "REVERSAL", "100.00", {
    reversalOf: "loan-payment-one",
    loanPayment: detail,
  });
  await show({
    path: "/app/activity",
    transactions: [payment, reversal],
  });
  fireEvent.click(await screen.findByRole("button", { name: /Loan payment/ }));
  const paymentDialog = within(
    await screen.findByRole("dialog", { name: "Transaction details" }),
  );
  expect(await paymentDialog.findByText("Payment breakdown")).toBeVisible();
  expect(paymentDialog.getByText("$75.00")).toBeVisible();
  expect(paymentDialog.getByText("$20.00")).toBeVisible();
  expect(paymentDialog.getByText("$5.00")).toBeVisible();
  expect(
    paymentDialog.queryByRole("button", { name: "Edit" }),
  ).not.toBeInTheDocument();
  fireEvent.click(paymentDialog.getByRole("button", { name: "Close" }));

  fireEvent.click(await screen.findByRole("button", { name: /Reversal/ }));
  const reversalDialog = within(
    await screen.findByRole("dialog", { name: "Transaction details" }),
  );
  expect(await reversalDialog.findByText("Reversal adjustments")).toBeVisible();
  expect(reversalDialog.getByText("-$75.00")).toBeVisible();
  expect(reversalDialog.getByText("-$20.00")).toBeVisible();
  expect(reversalDialog.getByText("-$5.00")).toBeVisible();
  expect(
    reversalDialog.getByRole("button", { name: "Original transaction" }),
  ).toBeVisible();
});

it("excludes loan accounts from ordinary expense selectors but allows a contextual loan charge", async () => {
  await show({ path: "/app/movements/new?type=EXPENSE" });
  const ordinarySelect = (await screen.findByLabelText(
    "Account",
  )) as HTMLSelectElement;
  await waitFor(() =>
    expect(
      within(ordinarySelect).getAllByRole("option").length,
    ).toBeGreaterThan(1),
  );
  expect(
    within(ordinarySelect).queryByRole("option", { name: /Auto loan/ }),
  ).not.toBeInTheDocument();
  expect(
    within(ordinarySelect).queryByRole("option", { name: /Friend debt/ }),
  ).not.toBeInTheDocument();
});

it("submits a contextual charge from a loan account as an EXPENSE", async () => {
  const { calls } = await show({
    path: `/app/movements/new?type=EXPENSE&accountId=${loanId}`,
    write: (call) => {
      if (call.method === "POST" && call.path === `${base}/transactions`) {
        return Response.json(
          movement("charge-one", "EXPENSE", "25.00", {
            accountId: loanId,
            counterAccountId: null,
            categoryId: foodId,
          }),
          { status: 201 },
        );
      }
      return undefined;
    },
  });
  const select = (await screen.findByLabelText("Account")) as HTMLSelectElement;
  expect(select).toHaveValue(loanId);
  fireEvent.change(screen.getByLabelText("Amount"), {
    target: { value: "25" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Save movement" }));
  expect(await screen.findByText("Movement saved.")).toBeVisible();
  const create = calls.find(
    (call) => call.method === "POST" && call.path === `${base}/transactions`,
  );
  expect(create?.body).toMatchObject({
    type: "EXPENSE",
    accountId: loanId,
    amount: "25.00",
  });
});
