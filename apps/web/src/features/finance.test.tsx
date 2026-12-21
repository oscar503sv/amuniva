import { focusManager } from "@tanstack/react-query";
import { watchDashboardInvalidation } from "./dashboard-invalidation.test-support";
import { apiClient } from "@amuniva/api-client";
import { createMemoryHistory, RouterProvider } from "@tanstack/react-router";
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import { makeRouter } from "../router";

vi.mock("@amuniva/api-client", async (importOriginal) => {
  const original = await importOriginal<typeof import("@amuniva/api-client")>();
  return {
    ...original,
    apiClient: { GET: vi.fn(), POST: vi.fn(), PATCH: vi.fn() },
  };
});

const get = apiClient.GET as unknown as ReturnType<
  typeof vi.fn<
    (
      path: string,
      options?: { params?: { query?: { cursor?: string; status?: string } } },
    ) => Promise<unknown>
  >
>;
const post = vi.mocked(apiClient.POST);
const patch = apiClient.PATCH as unknown as typeof post;
const spaceId = "personal";
const account = {
  id: "primary",
  name: "Wallet",
  type: "CASH",
  class: "ASSET",
  status: "ACTIVE",
  balance: "99999999999999.99",
  available: "99999999999999.99",
  earmarked: "0.00",
  earmarksOverdrawn: false,
  openingBalanceEditable: false,
  currency: "USD",
  includeInOverview: true,
  creditCard: null,
};
const movement = {
  id: "income",
  accountId: account.id,
  type: "INCOME",
  amount: "10.00",
  currency: "USD",
  effectiveDate: "2026-12-17",
  createdAt: "2026-12-17T03:00:00Z",
  description: null,
  categoryId: null,
  counterAccountId: null,
  reversalOf: null,
  reversedBy: null,
  obligationPayment: null,
};
const profile = {
  preferredLocale: "en",
  timeZone: "America/El_Salvador",
  remindersEnabled: true,
  email: "test@example.test",
};

function success(data: unknown) {
  return { data, response: new Response() };
}

function failure(status: number, code: string, fields?: string[]) {
  return {
    error: {
      error: {
        requestId: "test",
        message: "error",
        code,
        details: fields ? { fields } : {},
      },
    },
    response: new Response(null, { status }),
  };
}

async function show(path: string, { refetchOnWindowFocus = true } = {}) {
  vi.stubGlobal(
    "fetch",
    vi
      .fn()
      .mockImplementation(async (url: string) =>
        url.endsWith("/logout")
          ? new Response(null, { status: 204 })
          : Response.json(profile),
      ),
  );
  const history = createMemoryHistory({ initialEntries: [path] });
  const router = makeRouter("en", history);
  if (!refetchOnWindowFocus) {
    router.options.context!.queryClient.setQueryDefaults(["spaces"], {
      refetchOnWindowFocus: false,
    });
  }
  // Resolve the initial lazy route before starting the UI assertion clock.
  // Component queries still run on mount, including their loading and error states.
  await router.load();
  render(<RouterProvider router={router} />);
  return router;
}

async function openAccountActions() {
  fireEvent.click(await screen.findByRole("button", { name: "More actions" }));
  return screen.getByRole("menu", { name: "More actions" });
}

async function chooseAccountAction(name: string) {
  await openAccountActions();
  fireEvent.click(screen.getByRole("menuitem", { name }));
}

beforeEach(() => {
  post.mockReset();
  patch.mockReset();
  get.mockReset().mockImplementation(async (path, options) => {
    switch (path) {
      case "/api/v1/auth/session":
        return success({ userId: "owner" });
      case "/api/v1/spaces":
        return success([
          { id: "household", kind: "HOUSEHOLD", role: "OWNER" },
          { id: spaceId, kind: "PERSONAL", role: "OWNER", currencyCode: "USD" },
        ]);
      case "/api/v1/spaces/{spaceId}/accounts":
        return success({
          accounts: [
            account,
            { ...account, id: "secondary", name: "Bank", balance: "0.02" },
          ],
        });
      case "/api/v1/spaces/{spaceId}/accounts/{accountId}":
        return success(account);
      case "/api/v1/spaces/{spaceId}/accounts/{accountId}/installment-purchases":
        return success({ installmentPurchases: [], nextCursor: null });
      case "/api/v1/spaces/{spaceId}/reminders":
        return success({ reminders: [], count: 0, nextCursor: null });
      case "/api/v1/spaces/{spaceId}/obligations":
        return success({ obligations: [], nextCursor: null });
      case "/api/v1/spaces/{spaceId}/categories":
        return success({
          categories: [
            { id: "food", name: "Food", kind: "EXPENSE", active: true },
            { id: "salary", name: "Salary", kind: "INCOME", active: true },
            { id: "older", name: "Old income", kind: "INCOME", active: false },
          ],
        });
      case "/api/v1/spaces/{spaceId}/transactions/{transactionId}":
        return success(movement);
      case "/api/v1/spaces/{spaceId}/transactions": {
        const query = options?.params?.query as { cursor?: string };
        return success(
          query.cursor
            ? {
                transactions: [{ ...movement, id: "expense", type: "EXPENSE" }],
                nextCursor: null,
              }
            : { transactions: [movement], nextCursor: "cursor" },
        );
      }
      default:
        throw new Error(`Unexpected path ${path}`);
    }
  });
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.open = true;
        this.querySelector<HTMLElement>("input, button")?.focus();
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

it("reads only from the personal space, sums precisely, switches status and clears finance data on logout", async () => {
  const router = await show("/app/accounts");
  expect(await screen.findByText("$100,000,000,000,000.01")).toBeVisible();
  expect(get).toHaveBeenCalledWith(
    "/api/v1/spaces/{spaceId}/accounts",
    expect.objectContaining({
      params: { path: { spaceId }, query: { status: "ACTIVE" } },
    }),
  );
  fireEvent.change(screen.getByLabelText("Account status"), {
    target: { value: "ARCHIVED" },
  });
  await waitFor(() =>
    expect(router.state.location.search).toEqual({ status: "ARCHIVED" }),
  );
  expect(get).toHaveBeenCalledWith(
    "/api/v1/spaces/{spaceId}/accounts",
    expect.objectContaining({
      params: { path: { spaceId }, query: { status: "ARCHIVED" } },
    }),
  );
  fireEvent.click(screen.getByLabelText(/Account menu/));
  fireEvent.click(screen.getByRole("menuitem", { name: "Sign out" }));
  await waitFor(() =>
    expect(
      router.options.context.queryClient.getQueryCache().getAll(),
    ).toHaveLength(0),
  );
});

it("maps field errors, renews the creation key after validation and refreshes account lists", async () => {
  post
    .mockResolvedValueOnce(
      failure(422, "VALIDATION_FAILED", ["openingBalance"]),
    )
    .mockResolvedValueOnce(success(account));
  await show("/app/accounts");
  const trigger = await screen.findByRole("button", { name: "Create account" });
  trigger.focus();
  fireEvent.click(trigger);
  const dialog = screen.getByRole("dialog", { name: "Create account" });
  expect(within(dialog).getByLabelText("Name")).toHaveFocus();
  fireEvent.change(within(dialog).getByLabelText("Name"), {
    target: { value: "Pocket" },
  });
  const submit = within(dialog).getByRole("button", { name: "Create account" });
  fireEvent.click(submit);
  expect(post).not.toHaveBeenCalled();
  fireEvent.change(within(dialog).getByLabelText("Opening balance (USD)"), {
    target: { value: "0" },
  });
  fireEvent.click(submit);
  await waitFor(() =>
    expect(
      within(dialog).getByLabelText("Opening balance (USD)"),
    ).toHaveAttribute("aria-invalid", "true"),
  );
  fireEvent.click(submit);
  expect(await screen.findByText("Account saved.")).toBeVisible();
  expect(post).toHaveBeenCalledTimes(2);
  const [first, retry] = post.mock.calls.map(
    (call) =>
      call[1] as {
        body: unknown;
        params: { header: { "Idempotency-Key": string } };
      },
  );
  expect(retry!.body).toEqual(first!.body);
  expect(first!.params.header["Idempotency-Key"]).toBeTruthy();
  expect(retry!.params.header["Idempotency-Key"]).not.toBe(
    first!.params.header["Idempotency-Key"],
  );
  expect(trigger).toHaveFocus();
  await waitFor(() =>
    expect(
      get.mock.calls.filter(([path]) => path.endsWith("/accounts")).length,
    ).toBeGreaterThan(1),
  );
});

it("retains the reversal wait and idempotency key when reopening a movement", async () => {
  const rateLimit = {
    ...failure(429, "RATE_LIMITED"),
    response: new Response(null, {
      status: 429,
      headers: { "Retry-After": "2" },
    }),
  };
  let respond!: (response: typeof rateLimit) => void;
  const pending = new Promise<typeof rateLimit>((resolve) => {
    respond = resolve;
  });
  post
    .mockReturnValueOnce(pending)
    .mockResolvedValueOnce(success({ ...movement, type: "REVERSAL" }));
  await show("/app/activity");
  const row = await screen.findByRole("button", { name: /Income/ });
  fireEvent.click(row);
  fireEvent.click(
    await screen.findByRole("button", { name: "Reverse transaction" }),
  );
  // Web Crypto runs outside the fake clock. Control only the Retry-After window.
  const dialog = screen.getByRole("dialog");
  fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
  const retryReverse = within(dialog).getByRole("button", {
    name: "Reverse transaction",
  });
  expect(retryReverse).toHaveFocus();
  fireEvent.click(retryReverse);
  const reverse = within(dialog).getByRole("button", { name: "Confirm" });
  fireEvent.click(reverse);
  expect(reverse).toHaveAttribute("aria-busy", "true");
  fireEvent.click(reverse);
  fireEvent(dialog, new Event("cancel", { cancelable: true }));
  fireEvent.click(within(dialog).getByRole("button", { name: "Close" }));
  expect(dialog).toBeVisible();
  await waitFor(() => expect(post).toHaveBeenCalledTimes(1));
  expect(within(dialog).getByRole("button", { name: "Close" })).toBeDisabled();
  vi.useFakeTimers();
  try {
    await act(async () => {
      respond(rateLimit);
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(
      screen.getByRole("group", {
        name: "Too many attempts. Try again in 2 s.",
      }),
    ).toBeVisible();
    expect(screen.getByRole("button", { name: "Confirm" })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    await act(async () => {
      fireEvent.click(row);
      await vi.advanceTimersByTimeAsync(0);
    });
    fireEvent.click(
      screen.getByRole("button", { name: "Reverse transaction" }),
    );
    const confirm = screen.getByRole("button", { name: "Confirm" });
    expect(confirm).toBeDisabled();
    expect(post).toHaveBeenCalledTimes(1);

    await act(() => vi.advanceTimersByTimeAsync(2000));
    expect(confirm).toBeEnabled();
  } finally {
    vi.useRealTimers();
  }
  fireEvent.click(screen.getByRole("button", { name: "Confirm" }));
  expect(
    await within(screen.getByRole("dialog")).findByText("Reversal recorded."),
  ).toBeVisible();
  expect(post).toHaveBeenCalledTimes(2);
  expect(post.mock.calls[0]).toEqual(post.mock.calls[1]);
  expect(post.mock.calls[0]?.[1]).toMatchObject({
    params: { header: { "Idempotency-Key": expect.any(String) } },
  });
});

it("keeps the card reversal direction when the original arrives on a later page", async () => {
  const original = {
    ...movement,
    type: "CARD_PAYMENT",
    counterAccountId: "card",
    reversedBy: "reversed",
  };
  const reversal = {
    ...original,
    id: "reversed",
    type: "REVERSAL",
    reversalOf: original.id,
    reversedBy: null,
  };
  const fallback = get.getMockImplementation();
  get.mockImplementation(async (path, options) => {
    if (path.endsWith("/accounts"))
      return success({
        accounts: [
          account,
          {
            ...account,
            id: "card",
            name: "Visa",
            type: "CREDIT_CARD",
            class: "LIABILITY",
          },
        ],
      });
    if (path.endsWith("/transactions"))
      return success(
        options?.params?.query?.cursor
          ? { transactions: [original], nextCursor: null }
          : { transactions: [reversal], nextCursor: "older" },
      );
    if (path.endsWith("/{transactionId}")) return success(reversal);
    return fallback?.(path, options);
  });
  await show("/app/activity");
  const row = await screen.findByRole("button", {
    name: /Reversal.*Visa → Wallet/,
  });
  fireEvent.click(screen.getByRole("button", { name: "Load more" }));
  await screen.findByText("Wallet → Visa");
  expect(row).toHaveTextContent("Visa → Wallet");
  fireEvent.click(row);
  expect(
    await within(screen.getByRole("dialog")).findByText("Visa → Wallet"),
  ).toBeVisible();
});

it("filters activity with the contract parameters and loads the next cursor", async () => {
  await show("/app/activity");
  await screen.findByRole("button", { name: /Income/ });
  fireEvent.change(screen.getByLabelText("Type"), {
    target: { value: "INCOME" },
  });
  fireEvent.change(screen.getByLabelText("Account"), {
    target: { value: account.id },
  });
  fireEvent.change(screen.getByLabelText("Category"), {
    target: { value: "food" },
  });
  fireEvent.change(screen.getByLabelText("From"), {
    target: { value: "2026-12-01" },
  });
  fireEvent.change(screen.getByLabelText("To"), {
    target: { value: "2026-12-31" },
  });
  const toggle = screen.getByRole("button", { name: "Filters 5" });
  fireEvent.click(toggle);
  expect(screen.getByLabelText("Type")).not.toBeVisible();
  fireEvent.click(toggle);
  expect(screen.getByLabelText("Type")).toHaveValue("INCOME");
  fireEvent.click(await screen.findByRole("button", { name: "Load more" }));
  expect(await screen.findByRole("button", { name: /Expense/ })).toBeVisible();
  expect(get).toHaveBeenCalledWith(
    "/api/v1/spaces/{spaceId}/transactions",
    expect.objectContaining({
      params: {
        path: { spaceId },
        query: {
          accountId: account.id,
          categoryId: "food",
          type: "INCOME",
          from: "2026-12-01",
          to: "2026-12-31",
          cursor: "cursor",
          limit: undefined,
        },
      },
    }),
  );
  fireEvent.click(screen.getByRole("button", { name: "Clear" }));
  for (const field of ["Type", "Account", "Category", "From", "To"])
    expect(screen.getByLabelText(field)).toHaveValue("");
  expect(toggle).toHaveAccessibleName("Filters");
});

it.each([
  [
    422,
    "RECEIVABLE_OVERPAYMENT",
    "Reversing this transaction would leave the receivable with a negative balance.",
  ],
  [409, "ALREADY_REVERSED", "This transaction has already been reversed."],
  [409, "NOT_REVERSIBLE", "This transaction cannot be reversed."],
  [
    422,
    "INSUFFICIENT_CASH",
    "There is insufficient cash to reverse this transaction.",
  ],
])(
  "shows a localized reversal error for %s %s",
  async (status, code, message) => {
    post.mockResolvedValueOnce(failure(status, code));
    await show("/app/activity");
    fireEvent.click(await screen.findByRole("button", { name: /Income/ }));
    fireEvent.click(
      await screen.findByRole("button", { name: "Reverse transaction" }),
    );
    fireEvent.click(screen.getByRole("button", { name: "Confirm" }));
    expect(await screen.findByText(message)).toBeVisible();
  },
);

it.each([
  ["CREDIT_CARD", "ACTIVE", true],
  ["BANK", "ACTIVE", false],
  ["CREDIT_CARD", "ARCHIVED", false],
])(
  "offers card payment navigation only on active cards (%s, %s)",
  async (type, status, canPay) => {
    const defaultGet = get.getMockImplementation();
    get.mockImplementation(async (path, options) =>
      path === "/api/v1/spaces/{spaceId}/accounts/{accountId}"
        ? success({ ...account, type, status })
        : defaultGet?.(path, options),
    );

    await show("/app/accounts/primary");
    await screen.findByRole("button", { name: "More actions" });
    const payment = screen.queryByRole("link", { name: "Pay card" });
    if (canPay) {
      const href = new URL(
        payment?.getAttribute("href") ?? "",
        "http://localhost",
      );
      expect(href.pathname).toBe("/app/movements/new");
      expect(href.searchParams.get("type")).toBe("CARD_PAYMENT");
      expect(href.searchParams.get("accountId")).toBe(account.id);
    } else {
      expect(payment).not.toBeInTheDocument();
    }
  },
);

it.each([
  ["ACTIVE", "Archive account", "archive"],
  ["ARCHIVED", "Reactivate account", "reactivate"],
])(
  "confirms a status change from %s and refreshes the account",
  async (status, label, action) => {
    const defaultGet = get.getMockImplementation();
    get.mockImplementation(async (path, options) => {
      if (path === "/api/v1/spaces")
        return success([{ id: spaceId, kind: "PERSONAL", role: "OWNER" }]);
      if (path === "/api/v1/spaces/{spaceId}/accounts/{accountId}")
        return success({ ...account, status });
      return defaultGet?.(path, options);
    });
    post.mockResolvedValueOnce(success(account));
    await show("/app/accounts/primary");
    await chooseAccountAction(label);
    const dialog = screen.getByRole("dialog", { name: label });
    expect(post).not.toHaveBeenCalled();
    const confirm = within(dialog).getByRole("button", { name: "Confirm" });
    fireEvent.click(confirm);
    expect(confirm).toHaveAttribute("aria-busy", "true");
    fireEvent.click(confirm);
    expect(await screen.findByText("Account saved.")).toBeVisible();
    expect(post).toHaveBeenCalledTimes(1);
    expect(post).toHaveBeenCalledWith(
      `/api/v1/spaces/{spaceId}/accounts/{accountId}/${action}`,
      {
        params: { path: { spaceId, accountId: account.id } },
      },
    );
    expect(get).toHaveBeenCalledWith(
      "/api/v1/spaces/{spaceId}/transactions",
      expect.objectContaining({
        params: expect.objectContaining({
          query: expect.objectContaining({ accountId: account.id }),
        }),
      }),
    );
  },
);

it("shows loading, an empty list and recovery from a read error", async () => {
  let finish!: (result: unknown) => void;
  const loading = new Promise((resolve) => {
    finish = resolve;
  });
  let firstSpacesRead = true;
  const fallback = get.getMockImplementation();
  get.mockImplementation(async (path, options) => {
    if (path === "/api/v1/spaces") {
      if (firstSpacesRead) {
        firstSpacesRead = false;
        return loading;
      }
      return success([
        { id: spaceId, kind: "PERSONAL", role: "OWNER", currencyCode: "USD" },
      ]);
    }
    if (path === "/api/v1/spaces/{spaceId}/accounts")
      return success({ accounts: [] });
    return fallback?.(path, options);
  });
  await show("/app/accounts");
  expect(await screen.findByText("Loading…")).toHaveRole("status");
  finish(failure(503, "AUTH_UNAVAILABLE"));
  fireEvent.click(
    await screen.findByRole("button", { name: /retry|try again/i }),
  );
  expect(
    await screen.findByText("You have no active accounts yet."),
  ).toBeVisible();
});

it("does not request history for an account denied by the server", async () => {
  const defaultGet = get.getMockImplementation();
  get.mockImplementation(async (path, options) => {
    if (path === "/api/v1/spaces")
      return success([{ id: spaceId, kind: "PERSONAL", role: "OWNER" }]);
    if (path === "/api/v1/spaces/{spaceId}/accounts/{accountId}")
      return failure(404, "NOT_FOUND");
    return defaultGet?.(path, options);
  });
  await show("/app/accounts/foreign");
  const heading = await screen.findByRole("heading", {
    name: "Page not found",
  });
  expect(heading).toHaveFocus();
  expect(
    within(screen.getByRole("main")).getByRole("link", {
      name: "Back to accounts",
    }),
  ).toHaveAttribute("href", "/app/accounts");
  expect(
    get.mock.calls
      .map(([path]) => path)
      .filter(
        (path) =>
          path !== "/api/v1/spaces/{spaceId}/reminders" &&
          path !== "/api/v1/auth/session",
      ),
  ).toEqual([
    "/api/v1/spaces",
    "/api/v1/spaces/{spaceId}/accounts/{accountId}",
  ]);
});

it("refreshes balances, history and movement detail after a successful reversal", async () => {
  post.mockResolvedValueOnce(
    success({
      ...movement,
      id: "reversal",
      type: "REVERSAL",
      reversalOf: movement.id,
    }),
  );
  const router = await show("/app/activity");
  const expectInvalidation = watchDashboardInvalidation(
    router.options.context.queryClient,
    spaceId,
  );
  fireEvent.click(await screen.findByRole("button", { name: /Income/ }));
  fireEvent.click(
    await screen.findByRole("button", { name: "Reverse transaction" }),
  );
  fireEvent.click(screen.getByRole("button", { name: "Confirm" }));
  const dialog = screen.getByRole("dialog", { name: "Transaction details" });
  expect(await within(dialog).findByText("Reversal recorded.")).toBeVisible();
  await expectInvalidation();
  expect(post).toHaveBeenCalledWith(
    "/api/v1/spaces/{spaceId}/transactions/{transactionId}/reversal",
    {
      params: {
        path: { spaceId, transactionId: movement.id },
        header: { "Idempotency-Key": expect.stringMatching(/^[\da-f-]{36}$/) },
      },
    },
  );
  for (const suffix of ["/accounts", "/transactions", "/{transactionId}"]) {
    expect(
      get.mock.calls.filter(([path]) => path.endsWith(suffix)).length,
    ).toBe(2);
  }
});

it("redirects a component query's expired session to login and clears the cache", async () => {
  get.mockResolvedValueOnce(failure(401, "UNAUTHENTICATED"));
  const router = await show("/app/accounts");
  await waitFor(() => expect(router.state.location.pathname).toBe("/login"));
  await waitFor(() =>
    expect(
      router.options.context.queryClient.getQueryCache().getAll(),
    ).toHaveLength(0),
  );
});

it.each([
  ["EXPENSE", "$10.00", "finance-reversal"],
  ["INCOME", "$10.00", "finance-reversal"],
  ["TRANSFER", "$10.00", "finance-reversal"],
  ["CARD_PAYMENT", "$10.00", "finance-reversal"],
])(
  "shows the reversal effect for %s and restores detail heading focus when following either link",
  async (type, amount, color) => {
    const original = { ...movement, type, reversedBy: "reversal" };
    const reversal = {
      ...movement,
      id: "reversal",
      type: "REVERSAL",
      reversalOf: original.id,
    };
    get.mockImplementation(async (path, options) => {
      if (path === "/api/v1/spaces")
        return success([{ id: spaceId, kind: "PERSONAL", role: "OWNER" }]);
      if (path.endsWith("/transactions"))
        return success({
          transactions: [original, reversal],
          nextCursor: null,
        });
      if (path.endsWith("/{transactionId}")) {
        const params = options?.params as { path?: { transactionId?: string } };
        return success(
          params.path?.transactionId === reversal.id ? reversal : original,
        );
      }
      return success({ accounts: [account], categories: [] });
    });
    await show("/app/activity");
    const row = await screen.findByRole("button", { name: /Reversal/ });
    expect(within(row).getByText(amount)).toHaveClass(color);
    fireEvent.click(row);
    const dialog = screen.getByRole("dialog");
    fireEvent.click(
      await within(dialog).findByRole("button", {
        name: "Original transaction",
      }),
    );
    expect(
      within(dialog).getByRole("heading", { name: "Transaction details" }),
    ).toHaveFocus();
    fireEvent.click(
      await within(dialog).findByRole("button", { name: "View reversal" }),
    );
    expect(
      within(dialog).getByRole("heading", { name: "Transaction details" }),
    ).toHaveFocus();
    expect(
      await within(dialog).findByRole("heading", {
        name: `Reversal · ${amount}`,
      }),
    ).toBeVisible();
  },
);

it.each([
  ["-5.00", "$100.00", "$15.00", "0"],
  ["120.00", "-$20.00", "$140.00", "100"],
  ["1.50", "$98.50", "$21.50", "2"],
  ["0.01", "$99.99", "$20.01", "1"],
])(
  "shows available credit and combined debt for a card balance of %s",
  async (balance, available, debt, utilization) => {
    const card = {
      ...account,
      name: "Card",
      type: "CREDIT_CARD",
      class: "LIABILITY",
      balance,
      creditCard: {
        color: "green",
        limit: "100.00",
        statementDay: 12,
        paymentDueDay: 24,
      },
    };
    get.mockImplementation(async (path) => {
      if (path === "/api/v1/spaces")
        return success([
          { id: spaceId, kind: "PERSONAL", role: "OWNER", currencyCode: "USD" },
        ]);
      if (path.endsWith("/accounts"))
        return success({
          accounts: [
            card,
            {
              ...card,
              id: "loan",
              name: "Loan",
              type: "OTHER_LIABILITY",
              balance: "20.00",
            },
          ],
        });
      return success({
        ...card,
        categories: [],
        transactions: [],
        nextCursor: null,
        accounts: [card],
      });
    });
    await show("/app/accounts");
    expect(await screen.findByText(debt)).toBeVisible();
    fireEvent.click(screen.getByRole("link", { name: /^Card\s*Credit card/ }));
    const availableLabel = await screen.findByText("Available credit");
    expect(availableLabel.nextElementSibling).toHaveTextContent(available);
    expect(
      screen.getByRole("meter", { name: "Credit utilization" }),
    ).toHaveAttribute("value", utilization);

    if (balance === "-5.00") {
      const creditLabel = screen.getByText("Credit balance");
      expect(creditLabel.nextElementSibling).toHaveTextContent("$5.00");
      expect(screen.queryByText("Outstanding balance")).toBeNull();
      fireEvent.click(screen.getByRole("button", { name: "Hide amounts" }));
      expect(creditLabel.nextElementSibling).toHaveTextContent("$••••");
      expect(creditLabel.nextElementSibling).toHaveTextContent("Amount hidden");
      expect(availableLabel.nextElementSibling).toHaveTextContent(
        "Amount hidden",
      );
      expect(screen.queryByText("$5.00")).toBeNull();
      expect(screen.queryByText("$100.00")).toBeNull();
      expect(screen.queryByRole("meter")).toBeNull();
    }
  },
);

it.each([
  ["/app/accounts", "Create account", "Create account", post],
  ["/app/accounts/primary", "Edit account", "Save", patch],
] as const)(
  "keeps the account dialog open during a pending mutation on %s",
  async (path, action, save, request) => {
    let finish!: (result: ReturnType<typeof success>) => void;
    const pending = new Promise<ReturnType<typeof success>>((resolve) => {
      finish = resolve;
    });
    request.mockReturnValueOnce(pending);
    await show(path);
    if (path === "/app/accounts/primary") {
      await chooseAccountAction(action);
    } else {
      fireEvent.click(await screen.findByRole("button", { name: action }));
    }
    const dialog = screen.getByRole("dialog", { name: action });
    fireEvent.change(within(dialog).getByLabelText("Name"), {
      target: { value: "New wallet" },
    });
    if (action === "Create account") {
      fireEvent.change(within(dialog).getByLabelText("Opening balance (USD)"), {
        target: { value: "0" },
      });
    }
    const submit = within(dialog).getByRole("button", { name: save });
    fireEvent.click(submit);
    expect(submit).toHaveAttribute("aria-busy", "true");
    fireEvent.click(submit);
    fireEvent(dialog, new Event("cancel", { cancelable: true }));
    fireEvent.click(within(dialog).getByRole("button", { name: "Close" }));
    expect(dialog).toBeVisible();
    await waitFor(() => expect(request).toHaveBeenCalledTimes(1));
    expect(submit).toHaveAttribute("aria-busy", "true");
    fireEvent.click(within(dialog).getByRole("button", { name: "Close" }));
    expect(dialog).toBeVisible();
    finish(success(account));
    await waitFor(() => expect(dialog).not.toBeInTheDocument());
    expect(request).toHaveBeenCalledTimes(1);
  },
);

it("explains why an account with movements cannot correct its opening balance", async () => {
  await show("/app/accounts/primary");
  await chooseAccountAction("Edit account");
  const editor = within(screen.getByRole("dialog", { name: "Edit account" }));
  expect(editor.queryByLabelText("Opening balance (USD)")).toBeNull();
  expect(
    editor.getByText(/use Adjust balance in the account details/),
  ).toBeVisible();
});

it("asks the user to reactivate an archived account before correcting its opening balance", async () => {
  const read = get.getMockImplementation()!;
  get.mockImplementation((path, options) =>
    path === "/api/v1/spaces/{spaceId}/accounts/{accountId}"
      ? Promise.resolve(success({ ...account, status: "ARCHIVED" }))
      : read(path, options),
  );
  await show("/app/accounts/primary");
  await chooseAccountAction("Edit account");
  const editor = within(screen.getByRole("dialog", { name: "Edit account" }));
  expect(editor.queryByLabelText("Opening balance (USD)")).toBeNull();
  expect(
    editor.getByText(
      "Reactivate the account to correct its opening balance if it still has no movements.",
    ),
  ).toBeVisible();
});

function mockEditableOpening() {
  const read = get.getMockImplementation()!;
  get.mockImplementation((path, options) =>
    path === "/api/v1/spaces/{spaceId}/accounts/{accountId}"
      ? Promise.resolve(
          success({
            ...account,
            balance: "12.00",
            openingBalanceEditable: true,
          }),
        )
      : read(path, options),
  );
}

function mockBalanceAdjustment(accountState: Partial<typeof account> = {}) {
  const read = get.getMockImplementation()!;
  const item = { ...account, balance: "100.00", ...accountState };
  const adjustment = {
    ...movement,
    id: "adjustment",
    type: "ADJUSTMENT",
    amount: "17.50",
    adjustment: { direction: "INCREASE" },
  };
  get.mockImplementation((path, options) => {
    switch (path) {
      case "/api/v1/spaces/{spaceId}/accounts/{accountId}":
        return Promise.resolve(success(item));
      case "/api/v1/spaces/{spaceId}/transactions":
        return Promise.resolve(
          success({ transactions: [adjustment], nextCursor: null }),
        );
      case "/api/v1/spaces/{spaceId}/transactions/{transactionId}":
        return Promise.resolve(success(adjustment));
      default:
        return read(path, options);
    }
  });
  return adjustment;
}

it("previews signed adjustments, prevents a zero adjustment, and shows a reversible activity entry", async () => {
  const adjustment = mockBalanceAdjustment();
  post.mockResolvedValue(success(adjustment));
  const router = await show("/app/accounts/primary");
  const expectInvalidation = watchDashboardInvalidation(
    router.options.context.queryClient,
    spaceId,
  );
  await chooseAccountAction("Adjust balance");
  const dialog = within(screen.getByRole("dialog", { name: "Adjust balance" }));
  const actual = dialog.getByLabelText("Actual balance (USD)");
  const submit = dialog.getByRole("button", { name: "Adjust balance" });
  expect(dialog.getByText("My space · Private")).toBeVisible();
  expect(dialog.getByText("Only you can see this movement.")).toBeVisible();
  expect(dialog.getByText("$100.00")).toBeVisible();
  fireEvent.change(actual, { target: { value: "100" } });
  expect(dialog.getByRole("status")).toHaveTextContent(
    "The actual balance matches the current balance",
  );
  expect(submit).toBeDisabled();
  fireEvent.click(submit);
  expect(post).not.toHaveBeenCalled();

  fireEvent.change(actual, { target: { value: "82.50" } });
  expect(dialog.getByRole("status")).toHaveTextContent("-$17.50");
  fireEvent.change(actual, { target: { value: "117.50" } });
  expect(dialog.getByRole("status")).toHaveTextContent("+$17.50");
  fireEvent.click(submit);
  expect(submit).toHaveAttribute("aria-busy", "true");
  fireEvent.click(submit);
  expect(await screen.findByText("Balance adjustment recorded.")).toBeVisible();
  expect(post).toHaveBeenCalledTimes(1);
  await expectInvalidation();
  expect(post).toHaveBeenCalledWith(
    "/api/v1/spaces/{spaceId}/accounts/{accountId}/balance-adjustment",
    expect.objectContaining({
      body: expect.objectContaining({ actualBalance: "117.50" }),
      params: expect.objectContaining({
        header: { "Idempotency-Key": expect.any(String) },
      }),
    }),
  );
  fireEvent.click(screen.getByRole("button", { name: /Balance adjustment/ }));
  const detail = within(
    await screen.findByRole("dialog", { name: "Transaction details" }),
  );
  expect(
    await detail.findByRole("button", { name: "Reverse transaction" }),
  ).toBeVisible();
  expect(
    detail.queryByRole("button", { name: "Edit" }),
  ).not.toBeInTheDocument();
});

it.each([
  { status: "ACTIVE", openingBalanceEditable: true },
  { status: "ARCHIVED", openingBalanceEditable: false },
])("hides balance adjustment for account state %j", async (state) => {
  mockBalanceAdjustment(state);
  await show("/app/accounts/primary");
  expect(await screen.findByRole("heading", { name: "Wallet" })).toBeVisible();
  await openAccountActions();
  expect(
    screen.queryByRole("menuitem", { name: "Adjust balance" }),
  ).not.toBeInTheDocument();
});

it("honors Retry-After and keeps the adjustment key when a request is retried", async () => {
  mockBalanceAdjustment();
  const limited = failure(429, "RATE_LIMITED");
  limited.response.headers.set("Retry-After", "1");
  post
    .mockResolvedValueOnce(limited)
    .mockResolvedValueOnce(failure(409, "ACCOUNT_ARCHIVED"));
  await show("/app/accounts/primary");
  await chooseAccountAction("Adjust balance");
  const dialog = within(screen.getByRole("dialog", { name: "Adjust balance" }));
  const submit = dialog.getByRole("button", { name: "Adjust balance" });
  fireEvent.change(dialog.getByLabelText("Actual balance (USD)"), {
    target: { value: "117.50" },
  });
  fireEvent.click(submit);
  expect(
    await dialog.findByText(/try again in 1/i, {
      selector: '[aria-hidden="true"]',
    }),
  ).toBeVisible();
  expect(submit).toBeDisabled();
  fireEvent.click(submit);
  expect(post).toHaveBeenCalledTimes(1);
  await waitFor(() => expect(submit).toBeEnabled(), { timeout: 2000 });
  fireEvent.click(submit);
  expect(
    await dialog.findByText("Reactivate the account to continue."),
  ).toBeVisible();
  expect(post).toHaveBeenCalledTimes(2);
  expect(post.mock.calls[1]?.[1]).toEqual(post.mock.calls[0]?.[1]);
});

it.each([
  [
    "ADJUSTMENT",
    "INCREASE",
    "Balance adjustment",
    "+$17.50",
    "finance-increase",
    "+$••••",
  ],
  [
    "ADJUSTMENT",
    "DECREASE",
    "Balance adjustment",
    "-$17.50",
    "finance-decrease",
    "-$••••",
  ],
  ["REVERSAL", "DECREASE", "Reversal", "-$17.50", "finance-decrease", "-$••••"],
  ["REVERSAL", "INCREASE", "Reversal", "+$17.50", "finance-increase", "+$••••"],
])(
  "shows signed private amounts for %s %s without the original in the page",
  async (type, direction, label, signed, color, masked) => {
    const read = get.getMockImplementation()!;
    const item = {
      ...movement,
      type,
      amount: "17.50",
      adjustment: { direction },
      reversalOf: type === "REVERSAL" ? "another-page" : null,
    };
    get.mockImplementation((path, options) => {
      if (path === "/api/v1/spaces/{spaceId}/transactions") {
        return Promise.resolve(
          success({ transactions: [item], nextCursor: null }),
        );
      }
      if (path === "/api/v1/spaces/{spaceId}/transactions/{transactionId}") {
        return Promise.resolve(success(item));
      }
      return read(path, options);
    });
    await show("/app/activity");
    const row = await screen.findByRole("button", { name: new RegExp(label) });
    expect(within(row).getByText(signed)).toHaveClass(color);
    fireEvent.click(screen.getByRole("button", { name: "Hide amounts" }));
    expect(within(row).getByText(masked)).toHaveAttribute(
      "aria-hidden",
      "true",
    );
    expect(within(row).queryByText(signed)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Show amounts" }));
    fireEvent.click(row);
    const detail = within(
      await screen.findByRole("dialog", { name: "Transaction details" }),
    );
    expect(
      await detail.findByRole("heading", { name: `${label} · ${signed}` }),
    ).toHaveClass(color);
  },
);

it("masks the saved balance and live adjustment in privacy mode", async () => {
  mockBalanceAdjustment();
  await show("/app/accounts/primary");
  await screen.findByRole("button", { name: "More actions" });
  fireEvent.click(screen.getByRole("button", { name: "Hide amounts" }));
  await chooseAccountAction("Adjust balance");
  const dialog = within(screen.getByRole("dialog", { name: "Adjust balance" }));
  fireEvent.change(dialog.getByLabelText("Actual balance (USD)"), {
    target: { value: "117.50" },
  });
  expect(dialog.getByText("$••••")).toHaveAttribute("aria-hidden", "true");
  expect(dialog.getByText("+$••••")).toHaveAttribute("aria-hidden", "true");
  expect(dialog.getAllByText("Amount hidden")).toHaveLength(2);
  expect(dialog.queryByText(/100\.00|17\.50/)).not.toBeInTheDocument();
});

it("corrects a changed opening balance before updating account metadata", async () => {
  mockEditableOpening();
  post.mockResolvedValueOnce(
    success(account) as Awaited<ReturnType<typeof post>>,
  );
  patch.mockResolvedValueOnce(
    success(account) as Awaited<ReturnType<typeof patch>>,
  );
  await show("/app/accounts/primary");
  await chooseAccountAction("Edit account");
  const editor = within(screen.getByRole("dialog", { name: "Edit account" }));
  const opening = editor.getByLabelText("Opening balance (USD)");
  expect(opening).toHaveValue("12.00");
  fireEvent.change(opening, { target: { value: "0" } });
  fireEvent.change(editor.getByLabelText("Name"), {
    target: { value: "Updated" },
  });
  fireEvent.click(editor.getByRole("button", { name: "Save" }));
  await waitFor(() =>
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
  );
  expect(post).toHaveBeenCalledExactlyOnceWith(
    "/api/v1/spaces/{spaceId}/accounts/{accountId}/opening-balance-correction",
    {
      params: {
        path: { spaceId, accountId: account.id },
        header: { "Idempotency-Key": expect.any(String) },
      },
      body: { openingBalance: "0" },
    },
  );
  expect(patch).toHaveBeenCalledExactlyOnceWith(
    "/api/v1/spaces/{spaceId}/accounts/{accountId}",
    {
      params: { path: { spaceId, accountId: account.id } },
      body: { name: "Updated" },
    },
  );
  expect(post.mock.invocationCallOrder[0]!).toBeLessThan(
    patch.mock.invocationCallOrder[0]!,
  );
});

it("shows a correction conflict and leaves metadata unsaved", async () => {
  mockEditableOpening();
  post.mockResolvedValueOnce(failure(409, "OPENING_BALANCE_NOT_EDITABLE"));
  await show("/app/accounts/primary");
  await chooseAccountAction("Edit account");
  const editor = within(screen.getByRole("dialog", { name: "Edit account" }));
  fireEvent.change(editor.getByLabelText("Opening balance (USD)"), {
    target: { value: "13" },
  });
  fireEvent.change(editor.getByLabelText("Name"), {
    target: { value: "Updated" },
  });
  fireEvent.click(editor.getByRole("button", { name: "Save" }));
  expect(
    await editor.findByText(/The opening balance could not be corrected/),
  ).toBeVisible();
  expect(patch).not.toHaveBeenCalled();
});

it("reuses the correction key when a response is lost and skips an unchanged metadata patch", async () => {
  mockEditableOpening();
  post.mockRejectedValueOnce(new Error("Network request interrupted"));
  post.mockResolvedValueOnce(
    success(account) as Awaited<ReturnType<typeof post>>,
  );
  await show("/app/accounts/primary");
  await chooseAccountAction("Edit account");
  const dialog = screen.getByRole("dialog", { name: "Edit account" });
  const editor = within(dialog);
  fireEvent.change(editor.getByLabelText("Opening balance (USD)"), {
    target: { value: "13" },
  });
  const save = editor.getByRole("button", { name: "Save" });
  fireEvent.click(save);
  await editor.findByText(/We couldn’t complete the request/);
  await waitFor(() => expect(save).not.toHaveAttribute("aria-busy", "true"));
  fireEvent.click(save);
  await waitFor(() => expect(dialog).not.toBeInTheDocument());
  expect(post).toHaveBeenCalledTimes(2);
  expect(post.mock.calls[0]).toEqual(post.mock.calls[1]);
  expect(patch).not.toHaveBeenCalled();
});

it("retries metadata without repeating a confirmed correction when the patch fails", async () => {
  mockEditableOpening();
  post.mockResolvedValueOnce(
    success(account) as Awaited<ReturnType<typeof post>>,
  );
  patch.mockResolvedValueOnce(failure(500, "INTERNAL_ERROR"));
  patch.mockResolvedValueOnce(
    success(account) as Awaited<ReturnType<typeof patch>>,
  );
  await show("/app/accounts/primary");
  await chooseAccountAction("Edit account");
  const dialog = screen.getByRole("dialog", { name: "Edit account" });
  const editor = within(dialog);
  fireEvent.change(editor.getByLabelText("Opening balance (USD)"), {
    target: { value: "13" },
  });
  fireEvent.change(editor.getByLabelText("Name"), {
    target: { value: "Updated" },
  });
  const save = editor.getByRole("button", { name: "Save" });
  fireEvent.click(save);
  expect(
    await editor.findByText(/The opening balance was corrected/),
  ).toBeVisible();
  fireEvent.click(save);
  await waitFor(() => expect(dialog).not.toBeInTheDocument());
  expect(post).toHaveBeenCalledTimes(1);
  expect(patch).toHaveBeenCalledTimes(2);
});

it("redirects an expired mutation session and clears account data", async () => {
  post.mockResolvedValueOnce(failure(401, "UNAUTHENTICATED"));
  const router = await show("/app/accounts/primary");
  await chooseAccountAction("Archive account");
  fireEvent.click(
    within(screen.getByRole("dialog")).getByRole("button", { name: "Confirm" }),
  );
  await waitFor(() => expect(router.state.location.pathname).toBe("/login"));
  await waitFor(() =>
    expect(
      router.options.context.queryClient.getQueryCache().getAll(),
    ).toHaveLength(0),
  );
  expect(
    router.options.context.queryClient.getMutationCache().getAll(),
  ).toHaveLength(0);
});

it("shows the linked obligation payment in activity rows and details", async () => {
  const linked = {
    ...movement,
    obligationPayment: {
      occurrenceId: "0193d88a-9e4b-7ade-9856-a9c7ba23e6c1",
      obligationId: "0193d88a-9e4b-7ade-9856-a9c7ba23e6b1",
      obligationName: "Internet",
      dueDate: "2026-12-17",
    },
  };
  const baseGet = get.getMockImplementation()!;
  get.mockImplementation(async (path, options) => {
    if (path === "/api/v1/spaces/{spaceId}/transactions")
      return success({ transactions: [linked], nextCursor: null });
    if (path === "/api/v1/spaces/{spaceId}/transactions/{transactionId}")
      return success(linked);
    return baseGet(path, options);
  });
  await show("/app/activity");
  const row = await screen.findByRole("button", {
    name: /Payment of Internet/,
  });
  expect(row).toBeVisible();
  fireEvent.click(row);
  const dialog = await screen.findByRole("dialog", {
    name: "Transaction details",
  });
  expect(await within(dialog).findByText("Payment of Internet")).toBeVisible();
});

it("shows a shared expense share without an account and without reversal actions", async () => {
  const share = {
    ...movement,
    id: "share",
    type: "EXPENSE",
    accountId: null,
    categoryId: "food",
    amount: "60.00",
    description: "Compra compartida",
    sharedExpense: {
      expenseId: "0193d88a-9e4b-7ade-9856-a9c7ba23e6d1",
      householdId: "household",
    },
  };
  const baseGet = get.getMockImplementation()!;
  get.mockImplementation(async (path, options) => {
    if (path === "/api/v1/spaces/{spaceId}/transactions")
      return success({ transactions: [share], nextCursor: null });
    if (path === "/api/v1/spaces/{spaceId}/transactions/{transactionId}")
      return success(share);
    return baseGet(path, options);
  });
  await show("/app/activity");
  const row = await screen.findByRole("button", { name: /Shared expense/ });
  expect(row).toBeVisible();
  expect(within(row).queryByText("Account")).not.toBeInTheDocument();
  fireEvent.click(row);
  const dialog = await screen.findByRole("dialog", {
    name: "Transaction details",
  });
  expect(
    await within(dialog).findByText(/your share of a household/),
  ).toBeVisible();
  expect(
    within(dialog).queryByRole("button", { name: "Reverse transaction" }),
  ).not.toBeInTheDocument();
  expect(
    within(dialog).queryByRole("button", { name: "Edit" }),
  ).not.toBeInTheDocument();
  expect(
    await within(dialog).findByRole("link", {
      name: "View the shared expense",
    }),
  ).toHaveAttribute(
    "href",
    "/app/household/expenses/0193d88a-9e4b-7ade-9856-a9c7ba23e6d1",
  );
});

it("does not link a shared expense share once the person left that household", async () => {
  const share = {
    ...movement,
    id: "share",
    type: "EXPENSE",
    accountId: null,
    categoryId: "food",
    amount: "60.00",
    description: "Compra compartida",
    sharedExpense: {
      expenseId: "0193d88a-9e4b-7ade-9856-a9c7ba23e6d1",
      householdId: "former-household",
    },
  };
  const baseGet = get.getMockImplementation()!;
  get.mockImplementation(async (path, options) => {
    if (path === "/api/v1/spaces/{spaceId}/transactions")
      return success({ transactions: [share], nextCursor: null });
    if (path === "/api/v1/spaces/{spaceId}/transactions/{transactionId}")
      return success(share);
    return baseGet(path, options);
  });
  await show("/app/activity");
  fireEvent.click(
    await screen.findByRole("button", { name: /Shared expense/ }),
  );
  const dialog = await screen.findByRole("dialog", {
    name: "Transaction details",
  });
  expect(
    await within(dialog).findByText(/your share of a household/),
  ).toBeVisible();
  expect(
    within(dialog).queryByRole("link", { name: "View the shared expense" }),
  ).not.toBeInTheDocument();
});

it.each(["removed", "request failed"] as const)(
  "hides the shared expense link after focus revalidation when %s",
  async (outcome) => {
    const share = {
      ...movement,
      id: "share",
      type: "EXPENSE",
      accountId: null,
      categoryId: "food",
      amount: "60.00",
      description: "Compra compartida",
      sharedExpense: {
        expenseId: "0193d88a-9e4b-7ade-9856-a9c7ba23e6d1",
        householdId: "household",
      },
    };
    let revalidate = false;
    const baseGet = get.getMockImplementation()!;
    get.mockImplementation(async (path, options) => {
      if (path === "/api/v1/spaces/{spaceId}/transactions")
        return success({ transactions: [share], nextCursor: null });
      if (path === "/api/v1/spaces/{spaceId}/transactions/{transactionId}")
        return success(share);
      if (path === "/api/v1/spaces" && revalidate)
        return outcome === "removed"
          ? success([{ id: spaceId, kind: "PERSONAL", role: "OWNER" }])
          : failure(503, "SERVICE_UNAVAILABLE");
      return baseGet(path, options);
    });
    // Exercise the detail's explicit focus refresh independently of the
    // default focus behavior of the personal page's own space query.
    await show("/app/activity", { refetchOnWindowFocus: false });
    fireEvent.click(
      await screen.findByRole("button", { name: /Shared expense/ }),
    );
    const dialog = await screen.findByRole("dialog", {
      name: "Transaction details",
    });
    expect(
      await within(dialog).findByText(/your share of a household/),
    ).toBeVisible();
    const link = await within(dialog).findByRole("link", {
      name: "View the shared expense",
    });
    revalidate = true;
    try {
      act(() => {
        focusManager.setFocused(false);
        focusManager.setFocused(true);
      });
      await waitFor(() => expect(link).not.toBeInTheDocument());
      expect(dialog).toBeVisible();
    } finally {
      act(() => focusManager.setFocused(undefined));
    }
  },
);

it.each([
  ["ADJUSTMENT", "Shared expense refund", "+$8.00"],
  ["REVERSAL", "Refund reversal", "-$8.00"],
])(
  "shows the effect of a shared refund %s in isolation",
  async (type, label, amount) => {
    const item = {
      ...movement,
      type,
      amount: "-8.00",
      accountId: null,
      adjustment: null,
      reversalOf: type === "REVERSAL" ? "original" : null,
      sharedExpense: { expenseId: "refund", householdId: "household" },
    };
    const baseGet = get.getMockImplementation()!;
    get.mockImplementation(async (path, options) => {
      if (path === "/api/v1/spaces/{spaceId}/transactions")
        return success({ transactions: [item], nextCursor: null });
      return baseGet(path, options);
    });
    await show("/app/activity");
    const row = await screen.findByRole("button", { name: new RegExp(label) });
    expect(within(row).getByText(amount)).toBeVisible();
  },
);

it("shows a shared expense reversal as a positive amount when the original is not loaded", async () => {
  const reversal = {
    ...movement,
    id: "share-reversal",
    type: "REVERSAL",
    accountId: null,
    categoryId: "food",
    amount: "60.00",
    reversalOf: "share-not-in-page",
    sharedExpense: {
      expenseId: "0193d88a-9e4b-7ade-9856-a9c7ba23e6d1",
      householdId: "household",
    },
  };
  const baseGet = get.getMockImplementation()!;
  get.mockImplementation(async (path, options) => {
    if (path === "/api/v1/spaces/{spaceId}/transactions")
      return success({ transactions: [reversal], nextCursor: null });
    return baseGet(path, options);
  });
  await show("/app/activity");
  const row = await screen.findByRole("button", { name: /Reversal/ });
  expect(within(row).getByText(/^\+/)).toBeVisible();
});

it("edits movement metadata and refetches finance data", async () => {
  const updated = { ...movement, categoryId: "salary", description: "Payday" };
  const readFixture = get.getMockImplementation()!;
  let saved = false;
  get.mockImplementation((path, options) =>
    saved && path === "/api/v1/spaces/{spaceId}/transactions/{transactionId}"
      ? Promise.resolve(success(updated))
      : readFixture(path, options),
  );
  patch.mockImplementationOnce(async () => {
    saved = true;
    return success(updated) as Awaited<ReturnType<typeof patch>>;
  });
  const router = await show("/app/activity");
  const expectInvalidation = watchDashboardInvalidation(
    router.options.context.queryClient,
    spaceId,
  );
  fireEvent.click(await screen.findByRole("button", { name: /Income/ }));
  fireEvent.click(await screen.findByRole("button", { name: "Edit" }));
  const editor = within(screen.getByRole("dialog", { name: "Edit" }));
  expect(editor.getByText("My space · Private")).toBeVisible();
  expect(editor.getByText("Only you can see this movement.")).toBeVisible();
  expect(editor.queryByRole("option", { name: "Food" })).toBeNull();
  expect(editor.queryByRole("option", { name: "Old income" })).toBeNull();
  fireEvent.change(editor.getByLabelText("Category"), {
    target: { value: "salary" },
  });
  fireEvent.change(editor.getByLabelText("Description"), {
    target: { value: "Payday" },
  });
  fireEvent.click(editor.getByRole("button", { name: "Save" }));
  await waitFor(() =>
    expect(screen.queryByRole("dialog", { name: "Edit" })).toBeNull(),
  );
  expect(patch).toHaveBeenCalledWith(
    "/api/v1/spaces/{spaceId}/transactions/{transactionId}",
    {
      params: { path: { spaceId, transactionId: movement.id } },
      body: { categoryId: "salary", description: "Payday" },
    },
  );
  expect(await screen.findByText("Payday")).toBeVisible();
  await expectInvalidation();
  await waitFor(() =>
    expect(
      get.mock.calls.filter(
        ([path]) => path === "/api/v1/spaces/{spaceId}/transactions",
      ).length,
    ).toBeGreaterThan(1),
  );
});

it("keeps the edit retry wait and opens the existing reversal confirmation", async () => {
  patch.mockResolvedValueOnce({
    ...failure(429, "RATE_LIMITED"),
    response: new Response(null, {
      status: 429,
      headers: { "Retry-After": "60" },
    }),
  });
  await show("/app/activity");
  fireEvent.click(await screen.findByRole("button", { name: /Income/ }));
  fireEvent.click(await screen.findByRole("button", { name: "Edit" }));
  let editor = within(screen.getByRole("dialog", { name: "Edit" }));
  fireEvent.change(editor.getByLabelText("Description"), {
    target: { value: "Payday" },
  });
  fireEvent.click(editor.getByRole("button", { name: "Save" }));
  await waitFor(() =>
    expect(editor.getByRole("button", { name: "Save" })).toBeDisabled(),
  );
  fireEvent.click(editor.getByRole("button", { name: "Close" }));
  fireEvent.click(screen.getByRole("button", { name: "Edit" }));
  editor = within(screen.getByRole("dialog", { name: "Edit" }));
  fireEvent.change(editor.getByLabelText("Description"), {
    target: { value: "Try again" },
  });
  expect(editor.getByRole("button", { name: "Save" })).toBeDisabled();
  expect(patch).toHaveBeenCalledTimes(1);
  fireEvent.click(editor.getByRole("button", { name: "Reverse transaction" }));
  expect(screen.queryByRole("dialog", { name: "Edit" })).toBeNull();
  expect(screen.getByRole("button", { name: "Confirm" })).toBeVisible();
  expect(post).not.toHaveBeenCalled();
});

it("dismisses only the movement editor on Escape and returns to its opener", async () => {
  await show("/app/activity");
  fireEvent.click(await screen.findByRole("button", { name: /Income/ }));
  const edit = await screen.findByRole("button", { name: "Edit" });
  edit.focus();
  fireEvent.click(edit);
  const editor = screen.getByRole("dialog", { name: "Edit" });
  fireEvent(editor, new Event("cancel", { cancelable: true }));
  expect(editor).not.toBeInTheDocument();
  expect(
    screen.getByRole("dialog", { name: "Transaction details" }),
  ).toBeVisible();
  expect(edit).toHaveFocus();
});

it("accepts credit card days up to 31 and explains the month-end rule", async () => {
  post.mockResolvedValueOnce(
    success({
      ...account,
      id: "card",
      name: "Card",
      type: "CREDIT_CARD",
      class: "LIABILITY",
      creditCard: {
        color: "green",
        limit: null,
        statementDay: 30,
        paymentDueDay: 31,
      },
    }) as Awaited<ReturnType<typeof post>>,
  );
  await show("/app/accounts");
  fireEvent.click(
    await screen.findByRole("button", { name: "Create account" }),
  );
  const editor = within(screen.getByRole("dialog", { name: "Create account" }));
  fireEvent.change(editor.getByLabelText("Name"), {
    target: { value: "Card" },
  });
  fireEvent.change(editor.getByLabelText("Opening balance (USD)"), {
    target: { value: "0" },
  });
  fireEvent.change(editor.getByLabelText("Account type"), {
    target: { value: "CREDIT_CARD" },
  });
  const statement = editor.getByLabelText("Statement day");
  const due = editor.getByLabelText("Payment due day");
  const help = "If the month is shorter, the last day of the month is used.";
  expect(statement).toHaveAttribute("inputmode", "numeric");
  expect(due).toHaveAttribute("inputmode", "numeric");
  expect(statement).toHaveAccessibleDescription(help);
  expect(due).toHaveAccessibleDescription(help);
  fireEvent.change(statement, { target: { value: "30" } });
  fireEvent.change(due, { target: { value: "31" } });
  fireEvent.click(editor.getByRole("button", { name: "Create account" }));
  await waitFor(() => expect(post).toHaveBeenCalledTimes(1));
  expect(post).toHaveBeenCalledWith(
    "/api/v1/spaces/{spaceId}/accounts",
    expect.objectContaining({
      body: expect.objectContaining({
        creditCard: { statementDay: 30, paymentDueDay: 31 },
      }),
    }),
  );
});

it.each(["Statement day", "Payment due day"])(
  "shows a clear field error for an invalid %s",
  async (label) => {
    await show("/app/accounts");
    fireEvent.click(
      await screen.findByRole("button", { name: "Create account" }),
    );
    const editor = within(
      screen.getByRole("dialog", { name: "Create account" }),
    );
    fireEvent.change(editor.getByLabelText("Name"), {
      target: { value: "Card" },
    });
    fireEvent.change(editor.getByLabelText("Opening balance (USD)"), {
      target: { value: "0" },
    });
    fireEvent.change(editor.getByLabelText("Account type"), {
      target: { value: "CREDIT_CARD" },
    });
    const input = editor.getByLabelText(label);
    fireEvent.change(input, { target: { value: "32" } });
    fireEvent.click(editor.getByRole("button", { name: "Create account" }));
    expect(post).not.toHaveBeenCalled();
    expect(input).toHaveAttribute("aria-invalid", "true");
    const error = await editor.findByText("Enter a day between 1 and 31.");
    expect(error).toBeVisible();
    expect(input.getAttribute("aria-describedby")?.split(" ")).toContain(
      error.id,
    );
    expect(input).toHaveAccessibleDescription(
      `If the month is shorter, the last day of the month is used. Enter a day between 1 and 31.`,
    );
    expect(
      editor.queryByText("Check the fields and try again."),
    ).not.toBeInTheDocument();
  },
);

it("keeps overview, accounts, and movement details masked while navigating", async () => {
  const router = await show("/app");
  expect(await screen.findByText("$100,000,000,000,000.01")).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Hide amounts" }));
  expect(screen.getAllByText("$••••").length).toBeGreaterThan(0);
  expect(document.body).not.toHaveTextContent("100,000,000,000,000.01");

  await act(() =>
    router.navigate({ to: "/app/accounts", search: { status: undefined } }),
  );
  const wallet = await screen.findByRole("link", { name: /Wallet/ });
  expect(wallet).toHaveAccessibleName(/Amount hidden/);
  expect(wallet).not.toHaveTextContent("99,999,999,999,999.99");
  fireEvent.click(wallet);
  expect(await screen.findByRole("heading", { name: "Wallet" })).toBeVisible();
  expect(screen.getAllByText("Amount hidden").length).toBeGreaterThan(0);

  await act(() =>
    router.navigate({
      to: "/app/activity",
      search: { categoryId: undefined, from: undefined, to: undefined },
    }),
  );
  const movement = await screen.findByRole("button", {
    name: /Income.*Amount hidden/i,
  });
  expect(within(movement).getByText("+$••••")).toHaveAttribute(
    "aria-hidden",
    "true",
  );
  fireEvent.click(movement);
  const detail = await screen.findByRole("dialog", {
    name: "Transaction details",
  });
  expect(await within(detail).findByText("Amount hidden")).toBeInTheDocument();
  expect(detail.outerHTML).not.toContain("10.00");
});

it("previews the default and selected card colors in the new account form", async () => {
  await show("/app/accounts");
  fireEvent.click(
    await screen.findByRole("button", { name: "Create account" }),
  );
  const dialog = screen.getByRole("dialog", { name: "Create account" });
  const editor = within(dialog);
  expect(editor.queryByRole("group", { name: "Card color" })).toBeNull();
  fireEvent.change(editor.getByLabelText("Account type"), {
    target: { value: "CREDIT_CARD" },
  });
  const group = within(editor.getByRole("group", { name: "Card color" }));
  expect(group.getByRole("radio", { name: "Brand green" })).toBeChecked();
  const preview = dialog.querySelector(".credit-card-visual");
  expect(preview).toHaveAttribute("data-card-color", "green");
  expect(preview).toHaveTextContent("No limit set");
  fireEvent.change(editor.getByLabelText("Name"), {
    target: { value: "Travel card" },
  });
  expect(preview).toHaveTextContent("Travel card");
  fireEvent.click(group.getByRole("radio", { name: "Plum" }));
  expect(group.getByRole("radio", { name: "Plum" })).toBeChecked();
  expect(preview).toHaveAttribute("data-card-color", "plum");
  expect(preview).not.toHaveAttribute("style");
  expect(preview?.querySelector("[style]")).toBeNull();
  fireEvent.change(editor.getByLabelText("Opening balance (USD)"), {
    target: { value: "0" },
  });
  post.mockResolvedValueOnce(
    success(account) as Awaited<ReturnType<typeof post>>,
  );
  fireEvent.click(editor.getByRole("button", { name: "Create account" }));
  await waitFor(() => expect(post).toHaveBeenCalledTimes(1));
  expect(post).toHaveBeenCalledWith(
    "/api/v1/spaces/{spaceId}/accounts",
    expect.objectContaining({
      body: expect.objectContaining({
        creditCard: expect.objectContaining({ color: "plum" }),
      }),
    }),
  );
});

it("renders a private card detail and sends color-only edits as metadata", async () => {
  const card = {
    ...account,
    name: "Travel card",
    type: "CREDIT_CARD",
    class: "LIABILITY",
    balance: "25.00",
    creditCard: {
      color: "ocean",
      limit: "100.00",
      statementDay: 12,
      paymentDueDay: 24,
    },
  };
  const baseGet = get.getMockImplementation();
  get.mockImplementation((path, options) =>
    path.endsWith("/accounts/{accountId}")
      ? Promise.resolve(success(card))
      : baseGet!(path, options),
  );
  await show("/app/accounts/primary");
  const debt = await screen.findByText("$25.00");
  const visual = debt.closest(".credit-card-visual");
  expect(visual).toHaveAttribute("data-card-color", "ocean");
  expect(visual).toHaveTextContent("$75.00");
  expect(visual).toHaveTextContent("$100.00");
  expect(visual?.querySelector("meter")).toHaveAttribute("value", "25");
  expect(visual).not.toHaveAttribute("style");
  expect(visual?.querySelector("[style]")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Hide amounts" }));
  expect(
    within(visual as HTMLElement).getAllByText("Amount hidden"),
  ).toHaveLength(3);
  expect(visual).not.toHaveTextContent(/\$(25|75|100)\.00/);
  expect(visual?.querySelector("meter")).toBeNull();
  expect(screen.getByRole("link", { name: "Pay card" })).toBeVisible();
  await chooseAccountAction("Edit account");
  const editor = within(screen.getByRole("dialog", { name: "Edit account" }));
  expect(editor.getByRole("radio", { name: "Ocean" })).toBeChecked();
  fireEvent.click(editor.getByRole("radio", { name: "Plum" }));
  patch.mockResolvedValueOnce(
    success({
      ...card,
      creditCard: { ...card.creditCard, color: "plum" },
    }) as Awaited<ReturnType<typeof post>>,
  );
  fireEvent.click(editor.getByRole("button", { name: "Save" }));
  await waitFor(() =>
    expect(patch).toHaveBeenCalledWith(
      "/api/v1/spaces/{spaceId}/accounts/{accountId}",
      expect.objectContaining({ body: { cardColor: "plum" } }),
    ),
  );
  fireEvent.click(screen.getByRole("button", { name: "Show amounts" }));
});

it("renders card installment summary, purchase progress, and activity badge", async () => {
  const baseGet = get.getMockImplementation();
  const card = {
    ...account,
    name: "Visa",
    type: "CREDIT_CARD",
    class: "LIABILITY",
    balance: "100.00",
    creditCard: {
      color: "green",
      limit: "2000.00",
      statementDay: 10,
      paymentDueDay: 20,
    },
    installments: {
      monthlyDue: "33.33",
      activePlans: 1,
      pendingAmount: "75.03",
      pendingInstallments: 9,
    },
  };
  const plan = {
    installments: 12,
    installment: "8.33",
    firstInstallmentDate: "2026-12-20",
    paidInstallments: 3,
    annualRate: null,
  };
  const purchase = {
    transactionId: "installment-purchase",
    accountId: card.id,
    amount: "100.00",
    currency: "USD",
    effectiveDate: "2026-12-17",
    categoryId: "food",
    description: "Laptop",
    installments: 12,
    installment: "8.33",
    firstInstallmentDate: "2026-12-20",
    annualRate: null,
    paidInstallments: 3,
    pendingInstallments: 9,
    pendingAmount: "75.03",
    nextInstallmentDate: "2027-01-20",
    nextInstallmentAmount: "8.33",
    createdAt: "2026-12-17T03:00:00Z",
  };
  get.mockImplementation(async (path, options) => {
    if (path === "/api/v1/spaces")
      return success([{ id: spaceId, kind: "PERSONAL", role: "OWNER" }]);
    if (path === "/api/v1/spaces/{spaceId}/accounts/{accountId}")
      return success(card);
    if (
      path ===
      "/api/v1/spaces/{spaceId}/accounts/{accountId}/installment-purchases"
    )
      return success({ installmentPurchases: [purchase], nextCursor: null });
    if (path === "/api/v1/spaces/{spaceId}/transactions")
      return success({
        transactions: [
          {
            ...movement,
            type: "EXPENSE",
            accountId: card.id,
            installmentPlan: plan,
          },
        ],
        nextCursor: null,
      });
    if (path === "/api/v1/spaces/{spaceId}/accounts")
      return success({ accounts: [card] });
    return baseGet?.(path, options);
  });
  await show("/app/accounts/primary");
  expect(
    await screen.findByRole("heading", { name: "Installment purchases" }),
  ).toBeVisible();
  expect(screen.getByText("Installments this month")).toBeVisible();
  expect(screen.getByText("$33.33")).toBeVisible();
  expect(await screen.findByText("Laptop")).toBeVisible();
  const progress = screen.getByRole("progressbar", {
    name: "Installment purchase progress: 3 of 12",
  });
  expect(progress).toHaveAttribute("max", "12");
  expect(progress).toHaveAttribute("value", "3");
  expect(screen.getByText("Pending: $75.03")).toBeVisible();
  expect(
    screen.getByText(/Next installment: Jan 20, 2027 · \$8\.33/),
  ).toBeVisible();
  expect(screen.getByText("Installments 3/12")).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Hide amounts" }));
  expect(screen.queryByRole("progressbar")).toBeNull();
  expect(document.body.innerHTML).not.toMatch(/3 of 12|3\/12|75\.03|33\.33/);
});

it("shows the installment badge for a purchase in activity", async () => {
  const baseGet = get.getMockImplementation();
  get.mockImplementation(async (path, options) => {
    if (path === "/api/v1/spaces")
      return success([{ id: spaceId, kind: "PERSONAL", role: "OWNER" }]);
    if (path === "/api/v1/spaces/{spaceId}/transactions")
      return success({
        transactions: [
          {
            ...movement,
            type: "EXPENSE",
            description: "Bicycle $100",
            accountId: account.id,
            installmentPlan: {
              installments: 12,
              installment: "8.33",
              firstInstallmentDate: "2026-12-20",
              paidInstallments: 3,
              annualRate: null,
            },
          },
        ],
        nextCursor: null,
      });
    return baseGet?.(path, options);
  });
  await show("/app/activity");
  expect(await screen.findByText("Installments 3/12")).toBeVisible();
  expect(screen.getByText("Bicycle $100")).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Hide amounts" }));
  expect(document.body.innerHTML).not.toMatch(/Bicycle|3\/12/);
});

it("creates a payment obligation from an active card prefilled with the card and due day", async () => {
  const card = {
    ...account,
    id: "card",
    name: "Visa",
    type: "CREDIT_CARD",
    class: "LIABILITY",
    balance: "100.00",
    creditCard: {
      color: "green",
      limit: "2000.00",
      statementDay: 10,
      paymentDueDay: 20,
    },
    installments: null,
    paymentObligationId: null,
  };
  const baseGet = get.getMockImplementation();
  get.mockImplementation(async (path, options) => {
    if (path === "/api/v1/spaces")
      return success([
        { id: spaceId, kind: "PERSONAL", role: "OWNER", currencyCode: "USD" },
      ]);
    if (path === "/api/v1/spaces/{spaceId}/accounts/{accountId}")
      return success(card);
    if (path === "/api/v1/spaces/{spaceId}/accounts")
      return success({ accounts: [card, account] });
    return baseGet?.(path, options);
  });
  await show("/app/accounts/primary");
  fireEvent.click(
    await screen.findByRole("button", { name: "Create payment obligation" }),
  );
  await screen.findByRole("dialog", { name: "New obligation" });
  expect(
    await screen.findByLabelText("Card paid by this obligation (optional)"),
  ).toHaveValue("card");
  const dialog = within(screen.getByRole("dialog", { name: "New obligation" }));
  expect(dialog.getByLabelText("Day of month")).toHaveValue("20");
  fireEvent.change(dialog.getByLabelText("Name"), {
    target: { value: "Card bill" },
  });
  fireEvent.change(dialog.getByLabelText("Expected amount (USD)"), {
    target: { value: "50" },
  });
  post.mockResolvedValueOnce(
    success({ id: "obligation-new" }) as Awaited<ReturnType<typeof post>>,
  );
  fireEvent.click(dialog.getByRole("button", { name: "Save obligation" }));
  expect(await screen.findByText("Obligation saved.")).toBeVisible();
  expect(post).toHaveBeenCalledWith(
    "/api/v1/spaces/{spaceId}/obligations",
    expect.objectContaining({
      params: {
        path: { spaceId },
        header: { "Idempotency-Key": expect.any(String) },
      },
      body: expect.objectContaining({
        cardAccountId: "card",
        loanAccountId: null,
        recurrence: expect.objectContaining({ dayOfMonth: 20 }),
      }),
    }),
  );
});

it("hides the create payment obligation action when the card already has one", async () => {
  const card = {
    ...account,
    id: "card",
    name: "Visa",
    type: "CREDIT_CARD",
    class: "LIABILITY",
    balance: "100.00",
    creditCard: {
      color: "green",
      limit: "2000.00",
      statementDay: 10,
      paymentDueDay: 20,
    },
    installments: null,
    paymentObligationId: "obligation-linked",
  };
  const baseGet = get.getMockImplementation();
  get.mockImplementation(async (path, options) => {
    if (path === "/api/v1/spaces")
      return success([
        { id: spaceId, kind: "PERSONAL", role: "OWNER", currencyCode: "USD" },
      ]);
    if (path === "/api/v1/spaces/{spaceId}/accounts/{accountId}")
      return success(card);
    return baseGet?.(path, options);
  });
  await show("/app/accounts/primary");
  expect(await screen.findByRole("link", { name: "Pay card" })).toBeVisible();
  await waitFor(() =>
    expect(
      screen.queryByRole("button", { name: "Create payment obligation" }),
    ).not.toBeInTheDocument(),
  );
});

it.each([
  ["network", 0, "We couldn’t connect. Check your connection and try again."],
  [
    "server",
    500,
    "The service is having a temporary problem. Try again in a moment.",
  ],
  ["permission", 403, "You don’t have access to this section."],
  [
    "conflict",
    409,
    "The information changed while you were working. Try again.",
  ],
] as const)(
  "explains a %s error on accounts and recovers on retry",
  async (kind, status, message) => {
    const defaultGet = get.getMockImplementation();
    let failed = false;
    get.mockImplementation(async (path, options) => {
      if (!failed && path.endsWith("/accounts")) {
        failed = true;
        if (kind === "network") throw new TypeError("technical failure");
        return failure(status, "UNEXPECTED_ERROR");
      }
      return defaultGet?.(path, options);
    });
    await show("/app/accounts");
    expect(await screen.findByText(message)).toBeVisible();
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByText("Wallet")).toBeVisible();
  },
);

it.each([429, 503])(
  "honors Retry-After for a %i query response",
  async (status) => {
    const defaultGet = get.getMockImplementation();
    get.mockImplementation(async (path, options) =>
      path.endsWith("/accounts")
        ? {
            response: new Response(null, {
              status,
              headers: { "Retry-After": "30" },
            }),
          }
        : defaultGet?.(path, options),
    );
    await show("/app/accounts");
    await waitFor(() =>
      expect(screen.getByRole("button", { name: "Try again" })).toBeDisabled(),
    );
    expect(screen.getAllByText(/try again in 30 s/i).length).toBeGreaterThan(0);
    expect(
      get.mock.calls.filter(([path]) => path.endsWith("/accounts")),
    ).toHaveLength(1);
  },
);

it("keeps the other dashboard sections usable when accounts fail", async () => {
  const defaultGet = get.getMockImplementation();
  get.mockImplementation(async (path, options) => {
    if (path.endsWith("/accounts") && options?.params?.query?.status === "ALL")
      return failure(500, "UNEXPECTED_ERROR");
    if (path.endsWith("/budgets")) return success({ budgets: [] });
    if (path.endsWith("/goals")) return success({ goals: [] });
    if (path.endsWith("/obligation-occurrences"))
      return success({ occurrences: [] });
    return defaultGet?.(path, options);
  });
  await show("/app");
  expect(
    await screen.findByText("You don't have a budget for this month yet."),
  ).toBeVisible();
  expect(
    await screen.findByText("There are no goals with this status."),
  ).toBeVisible();
  expect(
    await screen.findByRole("heading", { name: "Recent transactions" }),
  ).toBeVisible();
  expect(
    await screen.findByText(
      "The service is having a temporary problem. Try again in a moment.",
    ),
  ).toBeVisible();
});

it("treats a forbidden goal deep link like a missing goal", async () => {
  const defaultGet = get.getMockImplementation();
  get.mockImplementation(async (path, options) =>
    path.endsWith("/goals/{goalId}")
      ? failure(403, "FORBIDDEN")
      : defaultGet?.(path, options),
  );
  await show("/app/goals/foreign");
  expect(
    await screen.findByRole("heading", { name: "Page not found" }),
  ).toHaveFocus();
  expect(
    within(screen.getByRole("main")).getByRole("link", {
      name: "Back to goals",
    }),
  ).toHaveAttribute("href", "/app/goals");
});

it("shows an account's balance, earmarks, available funds, and deficit", async () => {
  const earmarked = {
    ...account,
    balance: "5.00",
    earmarked: "7.00",
    available: "-2.00",
    earmarksOverdrawn: true,
  };
  const baseGet = get.getMockImplementation();
  get.mockImplementation((path, options) =>
    path.endsWith("/accounts/{accountId}")
      ? Promise.resolve(success(earmarked))
      : baseGet!(path, options),
  );
  await show("/app/accounts/primary");
  expect(
    await screen.findByText("Your earmarks exceed your balance"),
  ).toBeVisible();
  for (const [label, value] of [
    ["Balance", "$5.00"],
    ["Set aside for goals", "$7.00"],
    ["Available", "-$2.00"],
  ] as const) {
    expect(screen.getByText(label).nextElementSibling).toHaveTextContent(value);
  }
});

it("counts receivables as assets without adding them to available or earmarked funds", async () => {
  const baseGet = get.getMockImplementation();
  get.mockImplementation((path, options) =>
    path === "/api/v1/spaces/{spaceId}/accounts"
      ? Promise.resolve(
          success({
            accounts: [
              {
                ...account,
                balance: "100.00",
                earmarked: "30.00",
                available: "70.00",
              },
              {
                ...account,
                id: "receivable",
                type: "RECEIVABLE",
                balance: "50.00",
                earmarked: null,
                available: null,
              },
            ],
          }),
        )
      : baseGet!(path, options),
  );
  await show("/app");
  const assets = await screen.findByText("Assets", { selector: "dt" });
  expect(assets.nextElementSibling).toHaveTextContent("$150.00");
  expect(
    screen.getByText("Set aside for goals", { selector: "dt" })
      .nextElementSibling,
  ).toHaveTextContent("$30.00");
  expect(
    screen.getByText("Available", { selector: "dt" }).nextElementSibling,
  ).toHaveTextContent("$70.00");
});

it("shows account placeholders only on initial load, keeping cached rows on refetch", async () => {
  const fallback = get.getMockImplementation();
  let finish!: (value: unknown) => void;
  get.mockImplementation(async (path, options) => {
    if (path.endsWith("/accounts"))
      return new Promise((resolve) => {
        finish = resolve;
      });
    return fallback?.(path, options);
  });
  const router = await show("/app/accounts");
  await waitFor(() =>
    expect(
      document.querySelector('.ui-loading--cards[data-visible="true"]'),
    ).toBeInTheDocument(),
  );
  const first = finish;
  first(success({ accounts: [account] }));
  const wallet = await screen.findByRole("link", { name: /Wallet/ });
  const refresh = router.options.context.queryClient.invalidateQueries({
    queryKey: ["finance", spaceId, "accounts"],
  });
  await waitFor(() => expect(finish).not.toBe(first));
  expect(wallet).toBeVisible();
  expect(document.querySelector(".ui-skeleton")).toBeNull();
  await act(async () => {
    finish(success({ accounts: [] }));
    await refresh;
  });
  expect(
    await screen.findByText("You have no active accounts yet."),
  ).toBeVisible();
});

it.each([
  ["/app/accounts/primary", "Back to accounts", "/app/accounts"],
  ["/app/household/expenses", "Back to household", "/app/household"],
  [
    "/app/household/expenses/invalid",
    "Back to shared expenses",
    "/app/household/expenses",
  ],
  ["/app/household/balances", "Back to household", "/app/household"],
  ["/app/household/inbox", "Back to household", "/app/household"],
  ["/app/inbox", "Back to home", "/app"],
  ["/app/movements/new", "Back to home", "/app"],
  ["/app/settings/profile", "Back to home", "/app"],
])("links %s to its parent even on direct entry", async (path, name, href) => {
  await show(path);
  const link = await screen.findByRole("link", { name });
  expect(link).toHaveAttribute("href", href);
  expect(link).not.toHaveAttribute("aria-current");
  expect(link.querySelector("svg")).toHaveAttribute("aria-hidden", "true");
});
