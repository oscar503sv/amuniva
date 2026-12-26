import { setTestFetch } from "../movement-form/test-request";
import { watchDashboardInvalidation } from "../dashboard-invalidation.test-support";
import type { ApiSchemas } from "@amuniva/api-client";
import { createMemoryHistory } from "@tanstack/react-router";
import { renderRoute } from "../../render-route.test-support";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { messages } from "../../lib/messages";
import { makeRouter } from "../../router";
import { activityMessages } from "../../lib/catalogs/activity";
import { receivableMessages } from "../../lib/catalogs/receivables";

const spaceId = "personal";
const bankId = "bank";
const walletId = "wallet";
const receivableId = "receivable";
const incomeId = "income";
const expenseId = "expense";
const base = `/api/v1/spaces/${spaceId}`;
const today = "2026-12-17";

type Account = ApiSchemas["Account"];
type Category = ApiSchemas["Category"];
type Movement = ApiSchemas["Movement"];
type Receivable = ApiSchemas["Receivable"];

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

const receivableAccount = account({
  id: receivableId,
  name: "Loan to Juan",
  type: "RECEIVABLE",
  balance: "40.00",
});

const baseAccounts: Account[] = [
  account({ id: bankId, name: "Checking", type: "BANK", balance: "2000.00" }),
  account(),
  receivableAccount,
];

const categories: Category[] = [
  { id: incomeId, name: "Interest", kind: "INCOME", active: true },
  { id: expenseId, name: "Forgiven", kind: "EXPENSE", active: true },
];

const receivableFixture: Receivable = {
  accountId: receivableId,
  name: "Loan to Juan",
  type: "RECEIVABLE",
  currency: "USD",
  status: "ACTIVE",
  debtor: "Juan",
  originalAmount: "100.00",
  expectedDate: "2026-12-10",
  note: "Personal loan",
  pendingBalance: "40.00",
  collectedPercentage: "60.00",
  principalCollected: "60.00",
  interestCollected: "10.00",
  forgivenAmount: "5.00",
  updatedAt: "2026-12-17T00:00:00Z",
};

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
    counterAccountId: receivableId,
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
  receivable?: Receivable;
  categories?: Category[];
  transactions?: Movement[];
  hideAmounts?: boolean;
  read?: (call: Call) => Response | Promise<Response> | undefined;
  write?: (call: Call) => Response | Promise<Response> | undefined;
};

async function show(options: ShowOptions = {}) {
  const state = {
    accounts: (options.accounts ?? baseAccounts).map((item) => ({ ...item })),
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
        case `${base}/accounts/${receivableId}/receivable`:
          return Response.json(options.receivable ?? receivableFixture);
        case base + "/categories": {
          const kind = call.query.kind;
          return Response.json({
            categories: (options.categories ?? categories).filter(
              (category) => !kind || category.kind === kind,
            ),
          });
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

function createdReceivableAccount(overrides: Partial<Account> = {}): Account {
  return account({
    id: "receivable-new",
    name: "Loan to Ana",
    type: "RECEIVABLE",
    balance: "100.00",
    openingBalanceEditable: false,
    ...overrides,
  });
}

it("registers receivable and activity messages in both locales", () => {
  expect(Object.keys(receivableMessages.es).sort()).toEqual(
    Object.keys(receivableMessages.en).sort(),
  );
  expect(Object.keys(messages.en).sort()).toEqual(
    Object.keys(messages.es).sort(),
  );
  for (const [key, value] of Object.entries(receivableMessages.es)) {
    expect(messages.es[key as keyof typeof receivableMessages.es]).toBe(value);
    expect(messages.en[key as keyof typeof receivableMessages.en]).toBe(
      receivableMessages.en[key as keyof typeof receivableMessages.en],
    );
    expect(value.trim()).not.toBe("");
  }
  for (const value of Object.values(receivableMessages.en)) {
    expect(value.trim()).not.toBe("");
  }
  expect(activityMessages.es.RECEIVABLE_COLLECTION).toBe("Cobro");
  expect(activityMessages.es.receivableLendingLabel).toBe("Préstamo otorgado");
});

it("creates a receivable from a source account and validates its fields", async () => {
  const { calls } = await show({
    path: "/app/accounts",
    write: (call) => {
      if (call.method === "POST" && call.path === `${base}/accounts`) {
        return Response.json(createdReceivableAccount(), { status: 201 });
      }
      return undefined;
    },
  });
  fireEvent.click(
    await screen.findByRole("button", { name: "Create account" }),
  );
  const dialog = within(screen.getByRole("dialog", { name: "Create account" }));
  fireEvent.change(dialog.getByLabelText("Name"), {
    target: { value: "Loan to Ana" },
  });
  fireEvent.change(dialog.getByLabelText("Account type"), {
    target: { value: "RECEIVABLE" },
  });
  expect(
    dialog.getByRole("radio", { name: "It came from an account" }),
  ).toBeChecked();

  fireEvent.click(dialog.getByRole("button", { name: "Create account" }));
  expect(
    await dialog.findByText("Enter a debtor of 1 to 120 graphic characters."),
  ).toBeVisible();
  expect(
    dialog.getByText("Enter an original amount greater than zero."),
  ).toBeVisible();
  expect(dialog.getByText("Select the source account.")).toBeVisible();
  expect(calls.some((call) => call.method === "POST")).toBe(false);
  expect(dialog.getByLabelText("Debtor")).toHaveFocus();

  fireEvent.change(dialog.getByLabelText("Debtor"), {
    target: { value: "  Ana Pe\u0301rez  " },
  });
  fireEvent.change(dialog.getByLabelText("Original amount (USD)"), {
    target: { value: "100" },
  });
  fireEvent.change(dialog.getByLabelText("Expected collection date"), {
    target: { value: "2027-01-15" },
  });
  fireEvent.change(dialog.getByLabelText("Note (optional)"), {
    target: { value: "  Shared dinner  " },
  });
  fireEvent.change(dialog.getByLabelText("Source account"), {
    target: { value: bankId },
  });
  fireEvent.click(dialog.getByRole("button", { name: "Create account" }));
  expect(await screen.findByText("Account saved.")).toBeVisible();
  const create = calls.find(
    (call) => call.method === "POST" && call.path === `${base}/accounts`,
  );
  expect(create?.body).toEqual({
    name: "Loan to Ana",
    type: "RECEIVABLE",
    openingBalance: "0",
    includeInOverview: true,
    receivable: {
      debtor: "Ana Pérez",
      originalAmount: "100.00",
      expectedDate: "2027-01-15",
      note: "Shared dinner",
      sourceAccountId: bankId,
    },
  });
  expect(create?.key).toMatch(/^[0-9a-f-]{36}$/);
});

it("creates an existing receivable from an opening balance bounded by the original amount", async () => {
  const { calls } = await show({
    path: "/app/accounts",
    write: (call) => {
      if (call.method === "POST" && call.path === `${base}/accounts`) {
        return Response.json(
          createdReceivableAccount({ name: "Already owed", balance: "40.00" }),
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
    target: { value: "Already owed" },
  });
  fireEvent.change(dialog.getByLabelText("Account type"), {
    target: { value: "RECEIVABLE" },
  });
  fireEvent.click(dialog.getByRole("radio", { name: "They already owed me" }));
  fireEvent.change(dialog.getByLabelText("Debtor"), {
    target: { value: "Ana" },
  });
  fireEvent.change(dialog.getByLabelText("Original amount (USD)"), {
    target: { value: "100" },
  });
  fireEvent.change(dialog.getByLabelText("Current pending balance (USD)"), {
    target: { value: "150" },
  });
  fireEvent.click(dialog.getByRole("button", { name: "Create account" }));
  expect(
    await dialog.findByText(
      "Enter a valid pending balance that doesn't exceed the original amount.",
    ),
  ).toBeVisible();
  expect(calls.some((call) => call.method === "POST")).toBe(false);

  fireEvent.change(dialog.getByLabelText("Current pending balance (USD)"), {
    target: { value: "40" },
  });
  fireEvent.click(dialog.getByRole("button", { name: "Create account" }));
  expect(await screen.findByText("Account saved.")).toBeVisible();
  const create = calls.find(
    (call) => call.method === "POST" && call.path === `${base}/accounts`,
  );
  expect(create?.body).toMatchObject({
    name: "Already owed",
    type: "RECEIVABLE",
    openingBalance: "40.00",
    receivable: {
      debtor: "Ana",
      originalAmount: "100.00",
    },
  });
  const body = create?.body as ApiSchemas["CreateAccountRequest"];
  expect(body.receivable?.sourceAccountId).toBeUndefined();
  expect(body.receivable?.expectedDate).toBeUndefined();
  expect(body.receivable?.note).toBeUndefined();
});

it("shows receivable summary, overdue notice, and records a collection with BigInt total", async () => {
  const { calls, router } = await show({
    path: `/app/accounts/${receivableId}`,
    write: (call) => {
      if (
        call.method === "POST" &&
        call.path === `${base}/accounts/${receivableId}/receivable/collections`
      ) {
        return Response.json(
          movement("collection-one", "RECEIVABLE_COLLECTION", "70.00", {
            receivableCollection: {
              principal: "60.00",
              interest: "10.00",
              categoryId: incomeId,
            },
          }),
          { status: 201 },
        );
      }
      return undefined;
    },
  });
  expect(
    await screen.findByRole("heading", { name: "Loan to Juan", level: 1 }),
  ).toBeVisible();
  expect(await screen.findByText("$40.00")).toBeVisible();
  expect(screen.getByText("60.00% collected")).toBeVisible();
  const progress = screen.getByRole("progressbar", {
    name: "Collection progress",
  });
  expect(progress).toHaveAttribute("aria-valuetext", "60.00% collected");
  expect(screen.getByText("$60.00")).toBeVisible();
  expect(screen.getByText("$10.00")).toBeVisible();
  expect(screen.getByText("$5.00")).toBeVisible();
  expect(screen.getByText("Juan")).toBeVisible();
  expect(screen.getByText("Personal loan")).toBeVisible();
  expect(screen.getByText("Dec 10, 2026")).toBeVisible();
  expect(
    screen.getByText("The expected collection date has passed."),
  ).toBeVisible();

  const expectInvalidation = watchDashboardInvalidation(
    router.options.context.queryClient,
    spaceId,
  );
  fireEvent.click(screen.getByRole("button", { name: "Record collection" }));
  const dialog = within(
    screen.getByRole("dialog", { name: "Record collection" }),
  );
  expect(dialog.getByText("My space · Private")).toBeVisible();
  fireEvent.click(dialog.getByRole("button", { name: "Record collection" }));
  expect(
    (await dialog.findAllByText("Select an account")).some((element) =>
      element.classList.contains("ui-field__error"),
    ),
  ).toBe(true);
  expect(dialog.getByText("Enter a valid principal.")).toBeVisible();
  expect(dialog.queryByText("Enter valid interest.")).not.toBeInTheDocument();

  fireEvent.change(dialog.getByLabelText("Account receiving the collection"), {
    target: { value: bankId },
  });
  fireEvent.change(dialog.getByLabelText("Principal"), {
    target: { value: "50" },
  });
  fireEvent.change(dialog.getByLabelText("Interest (optional)"), {
    target: { value: "10" },
  });
  fireEvent.change(
    dialog.getByLabelText("Income category for interest (optional)"),
    { target: { value: incomeId } },
  );
  fireEvent.change(dialog.getByLabelText("Description (optional)"), {
    target: { value: "December collection" },
  });
  fireEvent.click(dialog.getByRole("button", { name: "Record collection" }));
  expect(
    await dialog.findByText("Principal exceeds the pending balance."),
  ).toBeVisible();
  expect(calls.some((call) => call.method === "POST")).toBe(false);

  fireEvent.change(dialog.getByLabelText("Principal"), {
    target: { value: "35" },
  });
  expect(dialog.getByText("$45.00")).toBeVisible();
  fireEvent.click(dialog.getByRole("button", { name: "Record collection" }));
  expect(await screen.findByText("Collection recorded.")).toBeVisible();
  await expectInvalidation();
  const collection = calls.find(
    (call) =>
      call.method === "POST" &&
      call.path === `${base}/accounts/${receivableId}/receivable/collections`,
  );
  expect(collection?.body).toEqual({
    accountId: bankId,
    principal: "35.00",
    interest: "10.00",
    categoryId: incomeId,
    effectiveDate: today,
    description: "December collection",
  });
  expect(collection?.key).toMatch(/^[0-9a-f-]{36}$/);
});

it("treats an empty collection interest as zero", async () => {
  const { calls } = await show({
    path: `/app/accounts/${receivableId}`,
    write: (call) =>
      call.path.endsWith("/receivable/collections")
        ? Response.json(
            movement("collection-two", "RECEIVABLE_COLLECTION", "20.00", {
              receivableCollection: {
                principal: "20.00",
                interest: "0.00",
                categoryId: null,
              },
            }),
            { status: 201 },
          )
        : undefined,
  });
  fireEvent.click(
    await screen.findByRole("button", { name: "Record collection" }),
  );
  const dialog = within(
    screen.getByRole("dialog", { name: "Record collection" }),
  );
  fireEvent.change(dialog.getByLabelText("Account receiving the collection"), {
    target: { value: bankId },
  });
  const interest = dialog.getByLabelText("Interest (optional)");
  fireEvent.change(interest, { target: { value: "1.234" } });
  fireEvent.change(dialog.getByLabelText("Principal"), {
    target: { value: "20" },
  });
  fireEvent.click(dialog.getByRole("button", { name: "Record collection" }));
  expect(await dialog.findByText("Enter valid interest.")).toBeVisible();
  expect(calls.some((call) => call.method === "POST")).toBe(false);

  fireEvent.change(interest, { target: { value: "" } });
  expect(dialog.getByText("$20.00")).toBeVisible();
  fireEvent.click(dialog.getByRole("button", { name: "Record collection" }));
  expect(await screen.findByText("Collection recorded.")).toBeVisible();
  expect(calls.find((call) => call.method === "POST")?.body).toEqual({
    accountId: bankId,
    principal: "20.00",
    interest: "0.00",
    effectiveDate: today,
  });
});

it("lends more, forgives with an explicit expense confirmation, and edits details", async () => {
  const { calls } = await show({
    path: `/app/accounts/${receivableId}`,
    write: (call) => {
      if (
        call.method === "POST" &&
        call.path === `${base}/accounts/${receivableId}/receivable/lendings`
      ) {
        return Response.json(movement("lending-one", "TRANSFER", "20.00"), {
          status: 201,
        });
      }
      if (call.method === "POST" && call.path === `${base}/transactions`) {
        return Response.json(
          movement("forgive-one", "EXPENSE", "5.00", {
            accountId: receivableId,
            counterAccountId: null,
            categoryId: expenseId,
          }),
          { status: 201 },
        );
      }
      if (
        call.method === "PATCH" &&
        call.path === `${base}/accounts/${receivableId}/receivable`
      ) {
        return Response.json({
          ...receivableFixture,
          debtor: "Juan Pérez",
          expectedDate: null,
          note: null,
        });
      }
      return undefined;
    },
  });
  expect(await screen.findByText("$40.00")).toBeVisible();

  fireEvent.click(screen.getByRole("button", { name: "Lend more" }));
  const lendingDialog = within(
    screen.getByRole("dialog", { name: "Lend more" }),
  );
  expect(lendingDialog.getByText("My space · Private")).toBeVisible();
  expect(
    within(lendingDialog.getByLabelText("Source account")).queryByRole(
      "option",
      { name: "Loan to Juan" },
    ),
  ).not.toBeInTheDocument();
  fireEvent.change(lendingDialog.getByLabelText("Source account"), {
    target: { value: bankId },
  });
  fireEvent.change(lendingDialog.getByLabelText("Amount (USD)"), {
    target: { value: "20" },
  });
  fireEvent.click(lendingDialog.getByRole("button", { name: "Lend more" }));
  expect(await screen.findByText("Loan issued recorded.")).toBeVisible();
  const lending = calls.find(
    (call) =>
      call.method === "POST" &&
      call.path === `${base}/accounts/${receivableId}/receivable/lendings`,
  );
  expect(lending?.body).toEqual({
    accountId: bankId,
    amount: "20.00",
    effectiveDate: today,
  });
  expect(lending?.key).toMatch(/^[0-9a-f-]{36}$/);

  fireEvent.click(screen.getByRole("button", { name: "Forgive" }));
  const forgiveDialog = within(
    screen.getByRole("dialog", { name: "Forgive receivable" }),
  );
  expect(
    forgiveDialog.getByText(
      "An expense will be recorded for the forgiven amount. It counts toward your budgets and reduces the pending balance; you can reverse it from Activity.",
    ),
  ).toBeVisible();
  fireEvent.click(forgiveDialog.getByRole("button", { name: "Forgive" }));
  expect(
    await forgiveDialog.findByText("Select an active expense category."),
  ).toBeVisible();
  fireEvent.change(forgiveDialog.getByLabelText("Expense category"), {
    target: { value: expenseId },
  });
  fireEvent.change(forgiveDialog.getByLabelText("Amount to forgive (USD)"), {
    target: { value: "5" },
  });
  fireEvent.click(forgiveDialog.getByRole("button", { name: "Forgive" }));
  expect(await screen.findByText("Forgiveness recorded.")).toBeVisible();
  const forgive = calls.find(
    (call) => call.method === "POST" && call.path === `${base}/transactions`,
  );
  expect(forgive?.body).toEqual({
    type: "EXPENSE",
    accountId: receivableId,
    categoryId: expenseId,
    amount: "5.00",
    effectiveDate: today,
  });

  fireEvent.click(screen.getByRole("button", { name: "Edit details" }));
  const editDialog = within(
    screen.getByRole("dialog", { name: "Edit receivable details" }),
  );
  expect(editDialog.getByLabelText("Debtor")).toHaveValue("Juan");
  fireEvent.change(editDialog.getByLabelText("Debtor"), {
    target: { value: "  Juan Pe\u0301rez  " },
  });
  fireEvent.change(editDialog.getByLabelText("Expected collection date"), {
    target: { value: "" },
  });
  fireEvent.change(editDialog.getByLabelText("Note (optional)"), {
    target: { value: "" },
  });
  fireEvent.click(editDialog.getByRole("button", { name: "Save" }));
  expect(await screen.findByText("Receivable details updated.")).toBeVisible();
  const patch = calls.find(
    (call) =>
      call.method === "PATCH" &&
      call.path === `${base}/accounts/${receivableId}/receivable`,
  );
  expect(patch?.body).toEqual({
    debtor: "Juan Pérez",
    expectedDate: null,
    note: null,
  });
});

it("labels receivable collections and lendings in activity with a collection breakdown", async () => {
  const collection = movement("collect-one", "RECEIVABLE_COLLECTION", "70.00", {
    receivableCollection: {
      principal: "60.00",
      interest: "10.00",
      categoryId: incomeId,
    },
  });
  const lending = movement("lend-one", "TRANSFER", "100.00", {
    description: "Lent to Juan",
  });
  await show({
    path: "/app/activity",
    transactions: [collection, lending],
  });
  const collectionRow = await screen.findByRole("button", {
    name: /Collection/,
  });
  expect(collectionRow).toBeVisible();
  expect(
    await screen.findByRole("button", { name: /Loan issued/ }),
  ).toBeVisible();

  fireEvent.click(collectionRow);
  const detail = within(
    await screen.findByRole("dialog", { name: "Transaction details" }),
  );
  expect(await detail.findByText("Collection breakdown")).toBeVisible();
  expect(detail.getByText("$60.00")).toBeVisible();
  expect(detail.getByText("$10.00")).toBeVisible();
  expect(detail.getAllByText("Interest").length).toBeGreaterThan(0);
});

it("excludes receivables from ordinary movement source accounts but keeps them as transfer destination", async () => {
  await show({
    path: "/app/movements/new?type=TRANSFER",
  });
  const source = await screen.findByLabelText("From account");
  expect(
    within(source).queryByRole("option", { name: /Loan to Juan/ }),
  ).not.toBeInTheDocument();
  expect(
    within(source).getByRole("option", { name: /Checking/ }),
  ).toBeInTheDocument();
  const destination = screen.getByLabelText("To account");
  expect(
    within(destination).getByRole("option", { name: /Loan to Juan/ }),
  ).toBeInTheDocument();
});

it("offers balance adjustment for a receivable and rejects a negative pending balance", async () => {
  const { calls } = await show({
    path: `/app/accounts/${receivableId}`,
    write: (call) => {
      if (
        call.method === "POST" &&
        call.path === `${base}/accounts/${receivableId}/balance-adjustment`
      ) {
        return Response.json(
          movement("adjust-receivable", "ADJUSTMENT", "5.00", {
            accountId: receivableId,
            counterAccountId: null,
            adjustment: { direction: "INCREASE" },
          }),
          { status: 201 },
        );
      }
      return undefined;
    },
  });
  expect(await screen.findByText("$40.00")).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "More actions" }));
  fireEvent.click(screen.getByRole("menuitem", { name: "Adjust balance" }));
  const dialog = within(screen.getByRole("dialog", { name: "Adjust balance" }));
  const actual = dialog.getByLabelText("Actual balance (USD)");
  const submit = dialog.getByRole("button", { name: "Adjust balance" });
  fireEvent.change(actual, { target: { value: "-1" } });
  expect(
    await dialog.findByText(
      "The pending receivable balance must be zero or positive.",
    ),
  ).toBeVisible();
  expect(submit).toBeDisabled();
  expect(calls.some((call) => call.method === "POST")).toBe(false);

  fireEvent.change(actual, { target: { value: "45" } });
  expect(dialog.getByRole("status")).toHaveTextContent("+$5.00");
  fireEvent.click(submit);
  expect(await screen.findByText("Balance adjustment recorded.")).toBeVisible();
  const adjustment = calls.find(
    (call) =>
      call.method === "POST" &&
      call.path === `${base}/accounts/${receivableId}/balance-adjustment`,
  );
  expect(adjustment?.body).toEqual({
    actualBalance: "45",
    effectiveDate: today,
  });
  expect(adjustment?.key).toMatch(/^[0-9a-f-]{36}$/);
});

it("groups receivable domain actions and account management in an accessible menu", async () => {
  await show({ path: `/app/accounts/${receivableId}` });
  expect(await screen.findByText("$40.00")).toBeVisible();
  const domain = document.querySelector<HTMLElement>(
    ".account-actions__domain",
  );
  expect(domain).not.toBeNull();
  expect(domain).toHaveAttribute("data-count", "4");
  for (const label of [
    "Record collection",
    "Lend more",
    "Forgive",
    "Edit details",
  ]) {
    expect(
      within(domain as HTMLElement).getByRole("button", { name: label }),
    ).toBeVisible();
  }
  expect(screen.queryByRole("menu")).not.toBeInTheDocument();
  const trigger = screen.getByRole("button", { name: "More actions" });
  expect(trigger).toHaveAttribute("aria-haspopup", "menu");
  expect(trigger).toHaveAttribute("aria-expanded", "false");
  fireEvent.keyDown(trigger, { key: "ArrowDown" });
  const menu = screen.getByRole("menu", { name: "More actions" });
  expect(trigger).toHaveAttribute("aria-expanded", "true");
  const items = within(menu).getAllByRole("menuitem");
  expect(items.map((item) => item.textContent)).toEqual([
    "Edit account",
    "Adjust balance",
    "Archive account",
  ]);
  expect(items[0]).toHaveFocus();
  fireEvent.keyDown(items[0]!, { key: "ArrowDown" });
  expect(items[1]).toHaveFocus();
  fireEvent.keyDown(items[1]!, { key: "End" });
  expect(items[2]).toHaveFocus();
  expect(items[2]).toHaveAttribute("data-tone", "danger");
  fireEvent.keyDown(items[2]!, { key: "Escape" });
  expect(screen.queryByRole("menu")).not.toBeInTheDocument();
  expect(trigger).toHaveFocus();
  expect(trigger).toHaveAttribute("aria-expanded", "false");

  fireEvent.click(trigger);
  expect(screen.getByRole("menu")).toBeVisible();
  fireEvent.click(screen.getByRole("menuitem", { name: "Edit account" }));
  expect(screen.getByRole("dialog", { name: "Edit account" })).toBeVisible();
});

it("shows movement directions for loans, receivables, and their reversals in activity", async () => {
  const secondReceivableId = "receivable-two";
  const autoLoanId = "loan-auto";
  const mortgageId = "loan-mortgage";
  const accounts = [
    account({
      id: bankId,
      name: "Checking",
      type: "BANK",
      balance: "2000.00",
    }),
    receivableAccount,
    account({
      id: secondReceivableId,
      name: "Loan to Maria",
      type: "RECEIVABLE",
      balance: "50.00",
    }),
    account({
      id: autoLoanId,
      name: "Auto loan",
      type: "LOAN",
      class: "LIABILITY",
      balance: "800.00",
    }),
    account({
      id: mortgageId,
      name: "Mortgage",
      type: "LOAN",
      class: "LIABILITY",
      balance: "5000.00",
    }),
  ];
  const collection = movement("collection", "RECEIVABLE_COLLECTION", "70.00", {
    accountId: bankId,
    counterAccountId: receivableId,
    receivableCollection: {
      principal: "60.00",
      interest: "10.00",
      categoryId: incomeId,
    },
  });
  const collectionReversal = movement(
    "collection-reversal",
    "REVERSAL",
    "70.00",
    {
      accountId: bankId,
      counterAccountId: receivableId,
      reversalOf: collection.id,
      receivableCollection: {
        principal: "60.00",
        interest: "10.00",
        categoryId: incomeId,
      },
    },
  );
  const lending = movement("lending", "TRANSFER", "100.00", {
    accountId: bankId,
    counterAccountId: secondReceivableId,
  });
  const lendingReversal = movement("lending-reversal", "REVERSAL", "100.00", {
    accountId: bankId,
    counterAccountId: secondReceivableId,
    reversalOf: lending.id,
  });
  const loanPayment = movement("loan-payment", "LOAN_PAYMENT", "100.00", {
    accountId: bankId,
    counterAccountId: autoLoanId,
    loanPayment: {
      principal: "75.00",
      interest: "20.00",
      fees: "5.00",
      categoryId: expenseId,
    },
  });
  const loanPaymentReversal = movement(
    "loan-payment-reversal",
    "REVERSAL",
    "100.00",
    {
      accountId: bankId,
      counterAccountId: autoLoanId,
      reversalOf: loanPayment.id,
      loanPayment: {
        principal: "75.00",
        interest: "20.00",
        fees: "5.00",
        categoryId: expenseId,
      },
    },
  );
  const disbursement = movement("disbursement", "LOAN_DISBURSEMENT", "500.00", {
    accountId: bankId,
    counterAccountId: mortgageId,
  });
  const disbursementReversal = movement(
    "disbursement-reversal",
    "REVERSAL",
    "500.00",
    {
      accountId: bankId,
      counterAccountId: mortgageId,
      reversalOf: disbursement.id,
    },
  );
  await show({
    path: "/app/activity",
    accounts,
    transactions: [
      collection,
      collectionReversal,
      lending,
      lendingReversal,
      loanPayment,
      loanPaymentReversal,
      disbursement,
      disbursementReversal,
    ],
  });
  for (const direction of [
    "Loan to Juan → Checking",
    "Checking → Loan to Juan",
    "Checking → Loan to Maria",
    "Loan to Maria → Checking",
    "Checking → Auto loan",
    "Auto loan → Checking",
    "Mortgage → Checking",
    "Checking → Mortgage",
  ]) {
    expect(await screen.findByText(direction, { exact: false })).toBeVisible();
  }
});

it("hides amounts in the receivable summary when privacy mode is active", async () => {
  await show({ path: `/app/accounts/${receivableId}`, hideAmounts: true });
  expect(
    await screen.findByRole("heading", { name: "Loan to Juan", level: 1 }),
  ).toBeVisible();
  await waitFor(() =>
    expect(screen.getAllByText("Amount hidden").length).toBeGreaterThan(0),
  );
  expect(document.body).not.toHaveTextContent("60.00% collected");
  expect(screen.queryByRole("progressbar")).toBeNull();
  expect(document.querySelector("[stroke-dasharray]")).toBeNull();
  expect(document.body).not.toHaveTextContent("40.00");
  expect(document.body).not.toHaveTextContent("$10.00");
  expect(document.body).not.toHaveTextContent("$5.00");
});
