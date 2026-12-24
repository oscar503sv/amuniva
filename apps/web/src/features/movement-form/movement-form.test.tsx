import { webcrypto } from "node:crypto";
import { setTestFetch } from "./test-request";
import { watchDashboardInvalidation } from "../dashboard-invalidation.test-support";
import { createMemoryHistory } from "@tanstack/react-router";
import { renderRoute } from "../../render-route.test-support";
import {
  cleanup,
  act,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Profile } from "../../lib/api";
import { eventListKey } from "../../lib/queries/events";
import { accountsKey } from "../../lib/queries/accounts";
import { transactionsKey } from "../../lib/queries/transactions";
import { makeRouter } from "../../router";
import { todayInTimeZone } from "../../lib/effective-date";

const SPACE_ID = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a0";
const ACC_WALLET = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a1";
const ACC_BANK = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a2";
const ACC_CARD = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a3";
const ACC_LOAN = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a4";
const ACC_ARCHIVED = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a5";
const CAT_FOOD = "0193d88a-a633-739d-997a-f41a630af065";
const CAT_ARCHIVED = "0193d88a-a633-739d-997a-f41a630af066";
const CAT_SALARY = "0193d88a-a633-739d-997a-f41a630af067";

const baseProfile: Profile = {
  displayName: "Ada",
  email: "user@example.test",
  preferredLocale: "en",
  timeZone: "America/El_Salvador",
  remindersEnabled: true,
  householdEmails: true,
  marketingEmails: false,
  emailVerified: true,
  avatarIcon: null,
  avatarColor: null,
  weekStart: "MONDAY",
  hideAmountsByDefault: false,
};

const space = {
  id: SPACE_ID,
  kind: "PERSONAL",
  name: "Personal",
  currencyCode: "USD",
  role: "OWNER",
};

const account = (
  id: string,
  name: string,
  type: "CASH" | "BANK" | "OTHER_ASSET" | "CREDIT_CARD" | "OTHER_LIABILITY",
  balance: string,
  status: "ACTIVE" | "ARCHIVED" = "ACTIVE",
) => ({
  id,
  name,
  type,
  class:
    type === "CREDIT_CARD" || type === "OTHER_LIABILITY"
      ? "LIABILITY"
      : "ASSET",
  status,
  includeInOverview: true,
  currency: "USD",
  balance,
  available: balance,
  earmarked: "0.00",
  earmarksOverdrawn: false,
  creditCard:
    type === "CREDIT_CARD"
      ? { limit: "1000.00", statementDay: 10, paymentDueDay: 20, color: "plum" }
      : null,
  createdAt: "2026-01-01T00:00:00Z",
});

const accounts = [
  account(ACC_WALLET, "Wallet", "CASH", "100.00"),
  account(ACC_BANK, "Checking", "BANK", "250.50"),
  account(ACC_CARD, "Visa", "CREDIT_CARD", "80.00"),
  account(ACC_LOAN, "Loan", "OTHER_LIABILITY", "500.00"),
  account(ACC_ARCHIVED, "Old savings", "BANK", "10.00", "ARCHIVED"),
];

const categories = [
  { id: CAT_FOOD, kind: "EXPENSE", name: "Groceries", active: true },
  { id: CAT_ARCHIVED, kind: "EXPENSE", name: "Old category", active: false },
  { id: CAT_SALARY, kind: "INCOME", name: "Salary", active: true },
];

type RecordedCall = {
  method: string;
  path: string;
  headers: Headers;
  body: string;
};

type PostHandler = (
  body: string,
  headers: Headers,
  path: string,
) => Response | Promise<Response>;

function setupFetch(
  options: {
    profile?: Partial<Profile>;
    post?: PostHandler;
    events?: boolean;
  } = {},
) {
  const profile = { ...baseProfile, ...options.profile };
  const calls: RecordedCall[] = [];
  const fetchMock = vi.fn(
    async (
      input: Request | string | URL,
      init?: RequestInit,
    ): Promise<Response> => {
      let url: URL;
      let method: string;
      let headers: Headers;
      let body: string;
      if (typeof input === "string" || input instanceof URL) {
        url = new URL(String(input), "http://localhost");
        method = init?.method ?? "GET";
        headers = new Headers(init?.headers);
        body = typeof init?.body === "string" ? init.body : "";
      } else {
        url = new URL(input.url);
        method = input.method;
        headers = input.headers;
        body = method === "GET" ? "" : await input.text();
      }
      calls.push({
        method,
        path: `${url.pathname}${url.search}`,
        headers,
        body,
      });

      if (
        method === "GET" &&
        url.pathname.endsWith("/event-budgets") &&
        options.events
      ) {
        return Response.json({
          budgets: [{ id: CAT_FOOD, name: "Trip", status: "ACTIVE" }],
        });
      }
      if (method === "GET" && url.pathname === "/api/v1/auth/session") {
        return Response.json({ userId: "owner" });
      }
      if (method === "GET" && url.pathname === "/api/v1/me/profile") {
        return Response.json(profile);
      }
      if (method === "GET" && url.pathname === "/api/v1/spaces") {
        return Response.json([space]);
      }
      if (
        method === "GET" &&
        url.pathname === `/api/v1/spaces/${SPACE_ID}/accounts`
      ) {
        return Response.json({ accounts });
      }
      if (method === "GET" && url.pathname.endsWith("/installment-purchases")) {
        return Response.json({ installmentPurchases: [], nextCursor: null });
      }
      if (
        method === "GET" &&
        url.pathname.startsWith(`/api/v1/spaces/${SPACE_ID}/accounts/`)
      ) {
        const accountId = url.pathname.split("/").at(-1);
        const found = accounts.find((item) => item.id === accountId);
        if (!found) {
          return Response.json(
            {
              error: {
                code: "NOT_FOUND",
                message: "Not found",
                requestId: "test",
                details: {},
              },
            },
            { status: 404 },
          );
        }
        return Response.json(found);
      }
      if (
        method === "GET" &&
        url.pathname === `/api/v1/spaces/${SPACE_ID}/categories`
      ) {
        const kind = url.searchParams.get("kind");
        return Response.json({
          categories: kind
            ? categories.filter((category) => category.kind === kind)
            : categories,
        });
      }
      if (
        method === "GET" &&
        url.pathname === `/api/v1/spaces/${SPACE_ID}/transactions`
      ) {
        return Response.json({ transactions: [], nextCursor: null });
      }
      if (
        method === "POST" &&
        url.pathname === `/api/v1/spaces/${SPACE_ID}/transactions`
      ) {
        if (options.post) return options.post(body, headers, url.pathname);
        return createdResponse(body);
      }
      if (
        method === "POST" &&
        url.pathname ===
          `/api/v1/spaces/${SPACE_ID}/accounts/${ACC_CARD}/installment-purchases`
      ) {
        if (options.post) return options.post(body, headers, url.pathname);
        return installmentCreatedResponse(body);
      }
      return Response.json(
        {
          error: {
            code: "NOT_FOUND",
            message: "Not found",
            requestId: "test",
            details: {},
          },
        },
        { status: 404 },
      );
    },
  );
  setTestFetch(fetchMock as unknown as typeof fetch);
  return { calls, fetchMock };
}

function installmentCreatedResponse(
  body: string,
  responseHeaders?: HeadersInit,
) {
  const payload = JSON.parse(body) as {
    amount?: string;
    installments?: number;
    installment?: string;
    firstInstallmentDate?: string;
    annualRate?: string | null;
    categoryId?: string | null;
    description?: string | null;
    effectiveDate?: string;
  };
  return Response.json(
    {
      id: "0193d88a-9e4b-7ade-9856-a9c7ba23e6b1",
      type: "EXPENSE",
      accountId: ACC_CARD,
      counterAccountId: null,
      categoryId: payload.categoryId ?? null,
      amount: payload.amount ?? "0.00",
      currency: "USD",
      effectiveDate:
        payload.effectiveDate ?? todayInTimeZone(baseProfile.timeZone),
      description: payload.description ?? null,
      reversalOf: null,
      reversedBy: null,
      obligationPayment: null,
      adjustment: null,
      loanPayment: null,
      installmentPlan: {
        installments: payload.installments ?? 3,
        installment: payload.installment ?? "0.00",
        firstInstallmentDate: payload.firstInstallmentDate ?? "2027-01-15",
        paidInstallments: 0,
        annualRate: payload.annualRate ?? null,
      },
      createdAt: "2026-12-17T00:00:00Z",
    },
    { status: 201, headers: responseHeaders },
  );
}

function createdResponse(body: string, responseHeaders?: HeadersInit) {
  const payload = JSON.parse(body) as Record<string, unknown>;
  return Response.json(
    {
      id: "0193d88a-9e4b-7ade-9856-a9c7ba23e6b0",
      ...payload,
      counterAccountId: payload.counterAccountId ?? null,
      categoryId: payload.categoryId ?? null,
      description: payload.description ?? null,
      currency: "USD",
      reversalOf: null,
      reversedBy: null,
      obligationPayment: null,
      createdAt: "2026-12-17T00:00:00Z",
    },
    { status: 201, headers: responseHeaders },
  );
}

const postCalls = (calls: RecordedCall[]) =>
  calls.filter((call) => call.method === "POST");

async function renderAt(
  path: string,
  options: {
    profile?: Partial<Profile>;
    post?: PostHandler;
    events?: boolean;
  } = {},
) {
  const { calls, fetchMock } = setupFetch(options);
  const router = makeRouter(
    "en",
    createMemoryHistory({ initialEntries: [path] }),
  );
  await renderRoute(router);
  return { router, calls, fetchMock };
}

async function waitForForm(accountLabel = "Account") {
  await screen.findByRole("radiogroup", { name: "Movement type" });
  const accountSelect = (await screen.findByLabelText(
    accountLabel,
  )) as HTMLSelectElement;
  await waitFor(() =>
    expect(within(accountSelect).getAllByRole("option").length).toBeGreaterThan(
      1,
    ),
  );
  return accountSelect;
}

async function fillAmountAndSubmit(amount: string) {
  fireEvent.change(screen.getByLabelText("Amount"), {
    target: { value: amount },
  });
  fireEvent.click(screen.getByRole("button", { name: "Save movement" }));
}

afterEach(() => {
  vi.restoreAllMocks();
});

it.each(["accounts", "spaces"])(
  "keeps the draft and pending key on a failed %s refresh",
  async (resource) => {
    let sent = false;
    const { router, fetchMock, calls } = await renderAt(
      `/app/movements/new?accountId=${ACC_BANK}`,
      {
        post: () => {
          if (sent) return createdResponse("{}");
          sent = true;
          throw new TypeError("offline");
        },
      },
    );
    await screen.findByRole(
      "heading",
      { level: 1, name: "New movement" },
      { timeout: 3000 },
    );
    await waitForForm();
    await fillAmountAndSubmit("12.34");
    const retry = await screen.findByRole("button", { name: "Try again" });
    const client = router.options.context.queryClient;
    fetchMock.mockResolvedValueOnce(
      Response.json({ error: { code: "UNAVAILABLE" } }, { status: 503 }),
    );
    await act(async () => {
      await client.invalidateQueries({
        queryKey: resource === "accounts" ? accountsKey(SPACE_ID) : ["spaces"],
      });
    });
    expect(
      await screen.findByText(/couldn.t refresh the movement data/),
    ).toBeVisible();
    expect(screen.getByLabelText("Amount")).toHaveValue("12.34");
    fireEvent.click(retry);
    expect(await screen.findByText("Movement saved.")).toBeVisible();
    const posts = postCalls(calls);
    expect(posts[1]!.headers.get("Idempotency-Key")).toBe(
      posts[0]!.headers.get("Idempotency-Key"),
    );
  },
);

describe("movement payload construction", () => {
  it("builds an EXPENSE payload with category, comma amount, and description", async () => {
    const { calls, router } = await renderAt(
      `/app/movements/new?type=EXPENSE&accountId=${ACC_BANK}`,
    );
    const accountSelect = await waitForForm();
    const expectInvalidation = watchDashboardInvalidation(
      router.options.context.queryClient,
      SPACE_ID,
    );
    expect(accountSelect).toHaveValue(ACC_BANK);

    const categorySelect = screen.getByLabelText("Category");
    await waitFor(() => expect(categorySelect).toBeEnabled());
    expect(
      within(categorySelect).queryByRole("option", {
        name: "Old category",
      }),
    ).not.toBeInTheDocument();
    fireEvent.change(categorySelect, { target: { value: CAT_FOOD } });
    fireEvent.change(screen.getByLabelText("Description (optional)"), {
      target: { value: "  Supermercado  " },
    });
    const dateInput = screen.getByLabelText("Date") as HTMLInputElement;
    expect(dateInput.value).toBe(todayInTimeZone(baseProfile.timeZone));
    fireEvent.change(screen.getByLabelText("Amount"), {
      target: { value: "1.234,56" },
    });
    expect(screen.getByText("Formatted amount: $1,234.56")).toHaveAttribute(
      "aria-live",
      "polite",
    );
    fireEvent.click(screen.getByRole("button", { name: "Save movement" }));

    expect(await screen.findByText("Movement saved.")).toBeVisible();
    await expectInvalidation();
    const posts = postCalls(calls);
    expect(posts).toHaveLength(1);
    expect(posts[0]!.path).toBe(`/api/v1/spaces/${SPACE_ID}/transactions`);
    expect(JSON.parse(posts[0]!.body)).toEqual({
      type: "EXPENSE",
      accountId: ACC_BANK,
      categoryId: CAT_FOOD,
      amount: "1234.56",
      effectiveDate: dateInput.value,
      description: "Supermercado",
    });
    expect(JSON.parse(posts[0]!.body)).not.toHaveProperty("counterAccountId");
    expect(posts[0]!.headers.get("Idempotency-Key")).toBeTruthy();
  });

  it("builds an INCOME payload and filters source accounts to assets", async () => {
    const { calls } = await renderAt(
      `/app/movements/new?type=INCOME&accountId=${ACC_BANK}`,
    );
    const accountSelect = await waitForForm("Account");
    expect(
      within(accountSelect).queryByRole("option", { name: /Visa/ }),
    ).not.toBeInTheDocument();
    expect(
      within(accountSelect).queryByRole("option", { name: /Loan/ }),
    ).not.toBeInTheDocument();
    expect(
      within(accountSelect).getByRole("option", { name: /Wallet/ }),
    ).toBeInTheDocument();

    const categorySelect = screen.getByLabelText("Category");
    await waitFor(() => expect(categorySelect).toBeEnabled());
    fireEvent.change(categorySelect, { target: { value: CAT_SALARY } });
    fireEvent.change(screen.getByLabelText("Description (optional)"), {
      target: { value: "  Pay  " },
    });
    const dateInput = screen.getByLabelText("Date") as HTMLInputElement;
    await fillAmountAndSubmit("1200");

    expect(await screen.findByText("Movement saved.")).toBeVisible();
    const posts = postCalls(calls);
    expect(JSON.parse(posts[0]!.body)).toEqual({
      type: "INCOME",
      accountId: ACC_BANK,
      categoryId: CAT_SALARY,
      amount: "1200.00",
      effectiveDate: dateInput.value,
      description: "Pay",
    });
  });

  it("builds a TRANSFER payload and excludes the source from destinations", async () => {
    const { calls, router } = await renderAt(
      `/app/movements/new?type=TRANSFER&accountId=${ACC_WALLET}`,
    );
    const source = await waitForForm("From account");
    const expectInvalidation = watchDashboardInvalidation(
      router.options.context.queryClient,
      SPACE_ID,
    );
    expect(
      within(source).queryByRole("option", { name: /Visa/ }),
    ).not.toBeInTheDocument();

    const destination = screen.getByLabelText("To account");
    expect(
      within(destination).queryByRole("option", { name: /Wallet/ }),
    ).not.toBeInTheDocument();
    expect(
      within(destination).queryByRole("option", { name: /Loan/ }),
    ).not.toBeInTheDocument();
    expect(
      within(destination).queryByRole("option", { name: /Checking/ }),
    ).toBeInTheDocument();
    expect(screen.queryByLabelText("Category")).not.toBeInTheDocument();
    fireEvent.change(destination, { target: { value: ACC_BANK } });
    const dateInput = screen.getByLabelText("Date") as HTMLInputElement;
    await fillAmountAndSubmit("10.25");

    expect(await screen.findByText("Movement saved.")).toBeVisible();
    await expectInvalidation();
    const posts = postCalls(calls);
    expect(JSON.parse(posts[0]!.body)).toEqual({
      type: "TRANSFER",
      accountId: ACC_WALLET,
      counterAccountId: ACC_BANK,
      amount: "10.25",
      effectiveDate: dateInput.value,
    });
  });

  it("builds a CARD_PAYMENT payload and only offers credit cards", async () => {
    const { calls, router } = await renderAt(
      `/app/movements/new?type=CARD_PAYMENT&accountId=${ACC_BANK}`,
    );
    const source = await waitForForm("From account");
    const expectInvalidation = watchDashboardInvalidation(
      router.options.context.queryClient,
      SPACE_ID,
    );
    expect(
      within(source).queryByRole("option", { name: /Loan/ }),
    ).not.toBeInTheDocument();

    const card = screen.getByLabelText("Card");
    expect(
      within(card).queryByRole("option", { name: /Wallet/ }),
    ).not.toBeInTheDocument();
    expect(
      within(card).queryByRole("option", { name: /Checking/ }),
    ).not.toBeInTheDocument();
    expect(
      within(card).queryByRole("option", { name: /Loan/ }),
    ).not.toBeInTheDocument();
    expect(
      within(card).getByRole("option", { name: /Visa/ }),
    ).toBeInTheDocument();
    expect(screen.queryByLabelText("Category")).not.toBeInTheDocument();
    fireEvent.change(card, { target: { value: ACC_CARD } });
    const dateInput = screen.getByLabelText("Date") as HTMLInputElement;
    await fillAmountAndSubmit("50");

    expect(await screen.findByText("Movement saved.")).toBeVisible();
    await expectInvalidation();
    const posts = postCalls(calls);
    expect(JSON.parse(posts[0]!.body)).toEqual({
      type: "CARD_PAYMENT",
      accountId: ACC_BANK,
      counterAccountId: ACC_CARD,
      amount: "50.00",
      effectiveDate: dateInput.value,
    });
  });

  it("offers active assets and liabilities for EXPENSE", async () => {
    await renderAt(`/app/movements/new?type=EXPENSE&accountId=${ACC_BANK}`);
    const accountSelect = await waitForForm();
    expect(
      within(accountSelect).getByRole("option", { name: /Visa/ }),
    ).toBeInTheDocument();
    expect(
      within(accountSelect).getByRole("option", { name: /Loan/ }),
    ).toBeInTheDocument();
    expect(
      within(accountSelect).queryByRole("option", { name: /Old savings/ }),
    ).not.toBeInTheDocument();
    expect(accountSelect).toHaveTextContent("$250.50");
  });
});

describe("idempotency and submission protection", () => {
  it("sends one request for two rapid clicks", async () => {
    let resolvePost: ((response: Response) => void) | undefined;
    const pending = new Promise<Response>((resolve) => {
      resolvePost = resolve;
    });
    const { calls } = await renderAt(
      `/app/movements/new?type=EXPENSE&accountId=${ACC_BANK}`,
      { post: () => pending },
    );
    await waitForForm();
    fireEvent.change(screen.getByLabelText("Amount"), {
      target: { value: "25" },
    });
    const button = screen.getByRole("button", { name: "Save movement" });
    fireEvent.click(button);
    expect(button).toHaveAttribute("aria-busy", "true");
    fireEvent.click(button);
    await waitFor(() => expect(postCalls(calls)).toHaveLength(1));
    expect(button).toHaveAttribute("aria-busy", "true");
    expect(button).toHaveAttribute("aria-disabled", "true");
    fireEvent.click(button);
    expect(postCalls(calls)).toHaveLength(1);

    const posts = postCalls(calls);
    resolvePost!(createdResponse(posts[0]!.body));
    expect(await screen.findByText("Movement saved.")).toBeVisible();
    expect(postCalls(calls)).toHaveLength(1);
  });

  it("blocks all retries during Retry-After and reuses the key after expiry", async () => {
    let respond!: (response: Response) => void;
    const pending = new Promise<Response>((resolve) => {
      respond = resolve;
    });
    const { calls } = await renderAt(
      `/app/movements/new?type=EXPENSE&accountId=${ACC_BANK}`,
      {
        post: vi
          .fn<PostHandler>()
          .mockReturnValueOnce(pending)
          .mockImplementation(() => createdResponse("{}")),
      },
    );
    await waitForForm();
    const save = screen.getByRole("button", { name: "Save movement" });
    save.focus();
    // Wait for signing and dispatch before starting the simulated countdown.
    await fillAmountAndSubmit("25");
    await waitFor(() => expect(postCalls(calls)).toHaveLength(1));
    vi.useFakeTimers();
    try {
      await act(async () => {
        respond(
          new Response(null, {
            status: 429,
            headers: { "Retry-After": "3" },
          }),
        );
        await vi.advanceTimersByTimeAsync(0);
      });
      const retry = screen.getByRole("button", { name: "Try again" });
      const status = screen.getByRole("group", {
        name: "Too many attempts. Try again in 3 s.",
      });
      expect(status).toHaveFocus();
      expect(retry).toBeDisabled();
      expect(save).toBeDisabled();
      fireEvent.submit(save.closest("form")!);
      expect(postCalls(calls)).toHaveLength(1);
      const announcement = screen
        .getAllByText("Too many attempts. Try again in 3 s.")
        .find((node) => node.getAttribute("aria-live") === "polite");
      expect(announcement).toBeDefined();

      await act(() => vi.advanceTimersByTimeAsync(1000));
      expect(
        screen.getByText("Too many attempts. Try again in 2 s."),
      ).toHaveAttribute("aria-hidden", "true");
      expect(announcement).toHaveTextContent(
        "Too many attempts. Try again in 3 s.",
      );
      expect(retry).toBeDisabled();
      expect(status).toHaveFocus();

      await act(() => vi.advanceTimersByTimeAsync(2000));
      expect(announcement).toHaveTextContent("You can try again now.");
      expect(retry).toBeEnabled();
    } finally {
      vi.useRealTimers();
    }
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByText("Movement saved.")).toBeVisible();
    const posts = postCalls(calls);
    expect(posts).toHaveLength(2);
    expect(posts[0]!.headers.get("Idempotency-Key")).toBeTruthy();
    expect(posts[1]!.headers.get("Idempotency-Key")).toBe(
      posts[0]!.headers.get("Idempotency-Key"),
    );
  });

  it.each([
    [
      "rate limit without Retry-After",
      () => new Response(null, { status: 429 }),
      "There are too many requests. Wait a moment and try again.",
    ],
    [
      "network failure",
      () => Promise.reject(new TypeError("Failed to fetch")),
      "We couldn't connect to the service. Check your connection and try again.",
    ],
    [
      "server error",
      () =>
        Response.json(
          {
            error: {
              code: "INTERNAL_ERROR",
              message: "Error",
              requestId: "req",
              details: {},
            },
          },
          { status: 500 },
        ),
      "We couldn't save the movement. Try again.",
    ],
  ] as const)(
    "reuses the same Idempotency-Key on retry after %s",
    async (_label, firstResponse, errorText) => {
      let attempt = 0;
      const { calls } = await renderAt(
        `/app/movements/new?type=EXPENSE&accountId=${ACC_BANK}`,
        {
          post: () => {
            attempt += 1;
            return attempt === 1 ? firstResponse() : createdResponse("{}");
          },
        },
      );
      await waitForForm();
      await fillAmountAndSubmit("25");
      expect(await screen.findByText(errorText)).toBeVisible();
      fireEvent.click(await screen.findByRole("button", { name: "Try again" }));
      expect(await screen.findByText("Movement saved.")).toBeVisible();
      const posts = postCalls(calls);
      expect(posts).toHaveLength(2);
      const firstKey = posts[0]!.headers.get("Idempotency-Key");
      const secondKey = posts[1]!.headers.get("Idempotency-Key");
      expect(firstKey).toBeTruthy();
      expect(secondKey).toBe(firstKey);
    },
  );

  it("keeps the same Idempotency-Key when a change event resends the same value after a network error", async () => {
    let attempt = 0;
    const { calls } = await renderAt(
      `/app/movements/new?type=EXPENSE&accountId=${ACC_BANK}`,
      {
        post: () => {
          attempt += 1;
          return attempt === 1
            ? Promise.reject(new TypeError("Failed to fetch"))
            : createdResponse("{}");
        },
      },
    );
    await waitForForm();
    await fillAmountAndSubmit("25");
    expect(
      await screen.findByText(
        "We couldn't connect to the service. Check your connection and try again.",
      ),
    ).toBeVisible();
    const amount = screen.getByLabelText("Amount") as HTMLInputElement;
    // Force React's value tracker to dispatch onChange even though the DOM value
    // already matches the form state (e.g. re-pasting the same amount).
    (
      amount as unknown as {
        _valueTracker?: { setValue: (value: string) => void };
      }
    )._valueTracker?.setValue("24");
    fireEvent.change(amount, { target: { value: "25" } });
    fireEvent.click(await screen.findByRole("button", { name: "Try again" }));
    expect(await screen.findByText("Movement saved.")).toBeVisible();
    const posts = postCalls(calls);
    expect(posts).toHaveLength(2);
    expect(posts[1]!.headers.get("Idempotency-Key")).toBe(
      posts[0]!.headers.get("Idempotency-Key"),
    );
  });

  it("uses a new Idempotency-Key after a 400 validation error and data change", async () => {
    let attempt = 0;
    const { calls } = await renderAt(
      `/app/movements/new?type=EXPENSE&accountId=${ACC_BANK}`,
      {
        post: () => {
          attempt += 1;
          if (attempt === 1) {
            return Response.json(
              {
                error: {
                  code: "VALIDATION_FAILED",
                  message: "Invalid",
                  requestId: "req",
                  details: { fields: ["amount"] },
                },
              },
              { status: 400 },
            );
          }
          return createdResponse("{}");
        },
      },
    );
    await waitForForm();
    await fillAmountAndSubmit("25");
    expect(
      await screen.findByText("Enter a valid amount with up to 2 decimals."),
    ).toBeVisible();
    expect(
      screen.getByText("Check the highlighted fields and try again."),
    ).toBeVisible();
    const amountInput = screen.getByLabelText("Amount");
    expect(amountInput).toHaveAttribute("aria-invalid", "true");
    await waitFor(() => expect(amountInput).toHaveFocus());

    fireEvent.change(amountInput, { target: { value: "30.00" } });
    fireEvent.click(screen.getByRole("button", { name: "Save movement" }));
    expect(await screen.findByText("Movement saved.")).toBeVisible();
    const posts = postCalls(calls);
    expect(posts).toHaveLength(2);
    expect(posts[1]!.headers.get("Idempotency-Key")).not.toBe(
      posts[0]!.headers.get("Idempotency-Key"),
    );
  });
});

describe("error mapping", () => {
  it("does not mislabel an available balance rejection as cash", async () => {
    await renderAt(`/app/movements/new?accountId=${ACC_BANK}`, {
      post: () =>
        Response.json(
          {
            error: {
              code: "INSUFFICIENT_AVAILABLE",
              message: "Rejected",
              requestId: "req",
              details: {},
            },
          },
          { status: 422 },
        ),
    });
    const accountSelect = await waitForForm();
    await fillAmountAndSubmit("500");
    expect(
      await screen.findByText("This account has insufficient available funds."),
    ).toBeVisible();
    expect(accountSelect).not.toHaveAttribute("aria-invalid", "true");
  });

  it("maps INSUFFICIENT_CASH (422) to the form and the account field", async () => {
    await renderAt(`/app/movements/new?type=EXPENSE&accountId=${ACC_WALLET}`, {
      post: () =>
        Response.json(
          {
            error: {
              code: "INSUFFICIENT_CASH",
              message: "Insufficient cash",
              requestId: "req",
              details: {},
            },
          },
          { status: 422 },
        ),
    });
    const accountSelect = await waitForForm();
    await fillAmountAndSubmit("500");
    expect(
      await screen.findByText(
        "Cash can't go below zero. Adjust the amount or account.",
      ),
    ).toBeVisible();
    expect(
      screen.getByText("This account doesn't have enough balance."),
    ).toBeVisible();
    expect(accountSelect).toHaveAttribute("aria-invalid", "true");
    await waitFor(() => expect(accountSelect).toHaveFocus());
  });

  it("maps IDEMPOTENCY_KEY_REUSED (409) to a clear message", async () => {
    await renderAt(`/app/movements/new?type=EXPENSE&accountId=${ACC_BANK}`, {
      post: () =>
        Response.json(
          {
            error: {
              code: "IDEMPOTENCY_KEY_REUSED",
              message: "Reused",
              requestId: "req",
              details: {},
            },
          },
          { status: 409 },
        ),
    });
    await waitForForm();
    await fillAmountAndSubmit("25");
    expect(
      await screen.findByText(
        "You changed the data of a previous submission; try again.",
      ),
    ).toBeVisible();
  });

  it("maps VALIDATION_FAILED fields and focuses the first invalid field", async () => {
    await renderAt(`/app/movements/new?type=TRANSFER&accountId=${ACC_WALLET}`, {
      post: () =>
        Response.json(
          {
            error: {
              code: "VALIDATION_FAILED",
              message: "Invalid",
              requestId: "req",
              details: { fields: ["counterAccountId", "description"] },
            },
          },
          { status: 400 },
        ),
    });
    await waitForForm("From account");
    const destination = screen.getByLabelText("To account");
    fireEvent.change(destination, { target: { value: ACC_BANK } });
    await fillAmountAndSubmit("10");
    expect(
      await screen.findByText(
        "The destination account isn't valid for this movement.",
      ),
    ).toBeVisible();
    expect(destination).toHaveAttribute("aria-invalid", "true");
    await waitFor(() => expect(destination).toHaveFocus());
    expect(screen.getByLabelText("Description (optional)")).toHaveAttribute(
      "aria-invalid",
      "true",
    );
  });
});

describe("client validation and accessibility", () => {
  it("exposes labelled fields, a radiogroup, and focuses the first error", async () => {
    const { calls } = await renderAt("/app/movements/new");
    const group = await screen.findByRole("radiogroup", {
      name: "Movement type",
    });
    expect(within(group).getAllByRole("radio")).toHaveLength(4);
    expect(screen.getByRole("radio", { name: "Expense" })).toBeChecked();
    const accountSelect = await waitForForm();
    expect(screen.getByLabelText("Amount")).toHaveAttribute(
      "inputmode",
      "decimal",
    );
    const dateInput = screen.getByLabelText("Date") as HTMLInputElement;
    expect(dateInput).toHaveAttribute(
      "max",
      todayInTimeZone(baseProfile.timeZone),
    );
    expect(dateInput.value).toBe(todayInTimeZone(baseProfile.timeZone));

    fireEvent.click(screen.getByRole("button", { name: "Save movement" }));
    const accountError = await screen.findByText("Select an account.");
    expect(accountError).toBeVisible();
    expect(accountError.parentElement).toHaveAttribute("aria-live", "polite");
    expect(accountSelect).toHaveAttribute("aria-invalid", "true");
    await waitFor(() => expect(accountSelect).toHaveFocus());
    expect(screen.getByText("Fill in this field.")).toBeVisible();
    expect(postCalls(calls)).toHaveLength(0);
  });

  it("rejects future dates and malformed amounts on the client", async () => {
    let posted = false;
    const { calls } = await renderAt(
      `/app/movements/new?type=EXPENSE&accountId=${ACC_BANK}`,
      {
        post: () => {
          posted = true;
          return createdResponse("{}");
        },
      },
    );
    await waitForForm();
    const dateInput = screen.getByLabelText("Date");
    fireEvent.change(dateInput, { target: { value: "2999-01-01" } });
    await fillAmountAndSubmit("-5");
    expect(
      await screen.findByText("The date can't be in the future."),
    ).toBeVisible();
    expect(
      screen.getByText("Enter a valid amount with up to 2 decimals."),
    ).toBeVisible();
    const amount = screen.getByLabelText("Amount");
    await waitFor(() => expect(amount).toHaveFocus());
    expect(postCalls(calls)).toHaveLength(0);
    expect(posted).toBe(false);
  });

  it("switches types accessibly and resets incompatible selections", async () => {
    await renderAt(`/app/movements/new?type=TRANSFER&accountId=${ACC_BANK}`);
    const source = await waitForForm("From account");
    expect(screen.getByRole("radio", { name: "Transfer" })).toBeChecked();
    expect(source).toHaveValue(ACC_BANK);
    fireEvent.click(screen.getByRole("radio", { name: "Card payment" }));
    expect(screen.getByRole("radio", { name: "Card payment" })).toBeChecked();
    expect(source).toHaveValue(ACC_BANK);
    expect(screen.getByLabelText("Card")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("radio", { name: "Income" }));
    expect(screen.getByLabelText("Category")).toBeInTheDocument();
  });

  it("lets the shared 401 handler redirect to login and clear the cache", async () => {
    const { router } = await renderAt(
      `/app/movements/new?type=EXPENSE&accountId=${ACC_BANK}`,
      {
        post: () =>
          Response.json(
            {
              error: {
                code: "UNAUTHENTICATED",
                message: "Session expired",
                requestId: "req",
                details: {},
              },
            },
            { status: 401 },
          ),
      },
    );
    await waitForForm();
    await fillAmountAndSubmit("15");
    await waitFor(() => expect(router.state.location.pathname).toBe("/login"));
    await waitFor(() =>
      expect(
        router.options.context.queryClient.getQueryCache().getAll(),
      ).toHaveLength(0),
    );
  });

  it("localizes the form in Spanish", async () => {
    await renderAt("/app/movements/new", {
      profile: { preferredLocale: "es" },
    });
    await screen.findByRole("radiogroup", { name: "Tipo de movimiento" });
    expect(screen.getByRole("radio", { name: "Gasto" })).toBeChecked();
    expect(screen.getByLabelText("Importe")).toHaveAttribute(
      "inputmode",
      "decimal",
    );
    expect(
      screen.getByRole("button", { name: "Guardar movimiento" }),
    ).toBeVisible();
    expect(
      await screen.findByRole("heading", { name: "Nuevo movimiento" }),
    ).toBeVisible();
  });
});

describe("success flow", () => {
  it("invalidates AMU-033 finance queries and uses a new key for another movement", async () => {
    const { router, calls } = await renderAt(
      `/app/movements/new?type=EXPENSE&accountId=${ACC_BANK}`,
    );
    await waitForForm();
    const queryClient = router.options.context.queryClient;
    const accountsListKey = [...accountsKey(SPACE_ID), "list", "ALL"] as const;
    const activityKey = [...transactionsKey(SPACE_ID), {}] as const;
    queryClient.setQueryData(accountsListKey, { accounts: [] });
    queryClient.setQueryData(activityKey, {
      transactions: [],
      nextCursor: null,
    });
    const invalidate = vi.spyOn(queryClient, "invalidateQueries");

    await fillAmountAndSubmit("15");
    expect(await screen.findByText("Movement saved.")).toBeVisible();
    expect(invalidate).toHaveBeenCalledWith({
      queryKey: ["finance", SPACE_ID],
    });
    expect(queryClient.getQueryState(accountsListKey)?.isInvalidated).toBe(
      true,
    );
    expect(queryClient.getQueryState(activityKey)?.isInvalidated).toBe(true);
    expect(
      calls.filter(
        (call) =>
          call.method === "GET" &&
          call.path === `/api/v1/spaces/${SPACE_ID}/accounts?status=ACTIVE`,
      ).length,
    ).toBeGreaterThan(1);

    fireEvent.click(screen.getByRole("button", { name: "Record another" }));
    const accountSelect = (await screen.findByLabelText(
      "Account",
    )) as HTMLSelectElement;
    await waitFor(() => expect(accountSelect).toHaveValue(ACC_BANK));
    expect(screen.getByRole("radio", { name: "Expense" })).toBeChecked();
    const amount = screen.getByLabelText("Amount");
    expect(amount).toHaveValue("");
    await waitFor(() => expect(amount).toHaveFocus());
    expect(screen.queryByText("Movement saved.")).not.toBeInTheDocument();

    await fillAmountAndSubmit("20");
    expect(await screen.findByText("Movement saved.")).toBeVisible();
    const posts = postCalls(calls);
    expect(posts).toHaveLength(2);
    expect(posts[1]!.headers.get("Idempotency-Key")).not.toBe(
      posts[0]!.headers.get("Idempotency-Key"),
    );
  });
});

describe("contextual entry points", () => {
  it("exposes one new movement link in the Activity page header", async () => {
    await renderAt("/app/activity");
    const link = await screen.findByRole("link", { name: "New transaction" });
    expect(link).toHaveAttribute("href", "/app/movements/new");
    expect(link.closest(".page-header")).toBeInTheDocument();
  });

  it("opens the form pre-selected from an account detail", async () => {
    await renderAt(`/app/accounts/${ACC_BANK}`);
    const heading = await screen.findByRole("heading", { name: "Checking" });
    // The history empty state also links to a new transaction, without preselection.
    const link = await within(heading.closest("header")!).findByRole("link", {
      name: "New transaction",
    });
    expect(link).toHaveAttribute(
      "href",
      `/app/movements/new?accountId=${ACC_BANK}`,
    );
    fireEvent.click(link);
    const accountSelect = await waitForForm();
    expect(accountSelect).toHaveValue(ACC_BANK);
  });

  it("opens a card payment with the card as destination from a card detail", async () => {
    await renderAt(`/app/accounts/${ACC_CARD}`);
    const link = await screen.findByRole("link", { name: "Pay card" });
    expect(link).toHaveAttribute(
      "href",
      `/app/movements/new?type=CARD_PAYMENT&accountId=${ACC_CARD}`,
    );
    fireEvent.click(link);
    await screen.findByRole("radiogroup", { name: "Movement type" });
    await waitFor(() =>
      expect(screen.getByLabelText("Card")).toHaveValue(ACC_CARD),
    );
    expect(screen.getByLabelText("From account")).toHaveValue("");
    fireEvent.change(screen.getByLabelText("From account"), {
      target: { value: ACC_BANK },
    });
    expect(screen.getByLabelText("Card")).toHaveValue(ACC_CARD);
    expect(screen.getByRole("radio", { name: "Card payment" })).toBeChecked();
    const selection = (label: string) =>
      screen
        .getByLabelText(label)
        .closest(".movement-account")
        ?.querySelector(".movement-account__selection");
    expect(selection("Card")).toHaveTextContent("Visa");
    expect(
      selection("Card")?.querySelector("[data-card-color]"),
    ).toHaveAttribute("data-card-color", "plum");
    expect(selection("From account")).toHaveTextContent("Checking");
    fireEvent.change(screen.getByLabelText("From account"), {
      target: { value: ACC_WALLET },
    });
    expect(selection("From account")).toHaveTextContent("Wallet");
    expect(selection("Card")).toHaveTextContent("Visa");
  });
});

describe("security review regressions", () => {
  it("ignores an unknown accountId preset and shows the placeholder", async () => {
    await renderAt("/app/movements/new?accountId=foreign-account");
    const accountSelect = await waitForForm();
    expect(accountSelect).toHaveValue("");
    expect(
      within(accountSelect).getByRole("option", { name: "Select an account" }),
    ).toBeInTheDocument();
  });

  it("falls back to EXPENSE for an invalid type query parameter", async () => {
    await renderAt(`/app/movements/new?type=OPENING&accountId=${ACC_BANK}`);
    const accountSelect = await waitForForm();
    expect(accountSelect).toHaveValue(ACC_BANK);
    expect(screen.getByRole("radio", { name: "Expense" })).toBeChecked();
  });

  it("shows a generic message for unhandled statuses such as 403", async () => {
    const { calls } = await renderAt(
      `/app/movements/new?type=EXPENSE&accountId=${ACC_BANK}`,
      {
        post: () =>
          Response.json(
            {
              error: {
                code: "FORBIDDEN_ORIGIN",
                message: "Forbidden",
                requestId: "req",
                details: {},
              },
            },
            { status: 403 },
          ),
      },
    );
    await waitForForm();
    await fillAmountAndSubmit("15");
    expect(
      await screen.findByText("The movement couldn't be saved. Try again."),
    ).toBeVisible();
    expect(
      screen.queryByText("Check the highlighted fields and try again."),
    ).not.toBeInTheDocument();
    const posts = postCalls(calls);
    expect(posts).toHaveLength(1);
    expect(posts[0]!.headers.get("Idempotency-Key")).toBeTruthy();
  });

  it("counts descriptions in code points and rejects 501 code points", async () => {
    let posted = false;
    const { calls } = await renderAt(
      `/app/movements/new?type=EXPENSE&accountId=${ACC_BANK}`,
      {
        post: () => {
          posted = true;
          return createdResponse("{}");
        },
      },
    );
    await waitForForm();
    const emoji = "😀";
    fireEvent.change(screen.getByLabelText("Description (optional)"), {
      target: { value: emoji.repeat(500) },
    });
    await fillAmountAndSubmit("10");
    expect(await screen.findByText("Movement saved.")).toBeVisible();
    const firstPost = postCalls(calls)[0]!;
    const sent = JSON.parse(firstPost.body) as { description: string };
    expect([...sent.description]).toHaveLength(500);
    expect(posted).toBe(true);

    const second = await renderAt(
      `/app/movements/new?type=EXPENSE&accountId=${ACC_BANK}`,
    );
    await waitForForm();
    fireEvent.change(screen.getByLabelText("Description (optional)"), {
      target: { value: emoji.repeat(501) },
    });
    await fillAmountAndSubmit("10");
    expect(
      await screen.findByText("Description can be up to 500 characters."),
    ).toBeVisible();
    expect(postCalls(second.calls)).toHaveLength(0);
  });

  it("rejects format characters such as ZWJ in descriptions", async () => {
    const { calls } = await renderAt(
      `/app/movements/new?type=EXPENSE&accountId=${ACC_BANK}`,
    );
    await waitForForm();
    fireEvent.change(screen.getByLabelText("Description (optional)"), {
      target: { value: "a\u200Db" },
    });
    await fillAmountAndSubmit("10");
    expect(
      await screen.findByText(
        "Description contains characters that aren't allowed.",
      ),
    ).toBeVisible();
    expect(postCalls(calls)).toHaveLength(0);
  });
});

it("starts with the profile preference and masks account options but leaves the amount editable", async () => {
  await renderAt(`/app/movements/new?type=EXPENSE&accountId=${ACC_BANK}`, {
    profile: { hideAmountsByDefault: true },
  });
  const accounts = await waitForForm();
  expect(screen.getByRole("button", { name: "Show amounts" })).toBeVisible();
  const option = within(accounts).getAllByRole("option", {
    name: /Amount hidden/,
  })[0];
  expect(option).toHaveTextContent("$••••");
  expect(accounts.outerHTML).not.toContain("250.50");
  const selected = accounts
    .closest(".movement-account")
    ?.querySelector(".movement-account__selection");
  expect(selected).toHaveTextContent("Amount hidden");
  expect(selected?.outerHTML).not.toContain("250.50");
  const input = screen.getByLabelText("Amount");
  fireEvent.change(input, { target: { value: "1.234,56" } });
  expect(input).toHaveValue("1.234,56");
  expect(
    screen.queryByText("Formatted amount: $1,234.56"),
  ).not.toBeInTheDocument();
});

describe("installment purchases", () => {
  it("offers pay in installments only for expense purchases on credit cards", async () => {
    await renderAt(`/app/movements/new?type=EXPENSE&accountId=${ACC_BANK}`);
    await waitForForm();
    expect(
      screen.queryByLabelText("Pay in installments"),
    ).not.toBeInTheDocument();
  });

  it("submits an editable zero-rate installment plan with preview", async () => {
    const { calls } = await renderAt(
      `/app/movements/new?type=EXPENSE&accountId=${ACC_CARD}`,
    );
    const accountSelect = await waitForForm();
    expect(accountSelect).toHaveValue(ACC_CARD);
    const toggle = screen.getByLabelText("Pay in installments");
    expect(toggle).not.toBeChecked();
    fireEvent.click(toggle);
    expect(toggle).toBeChecked();

    const count = screen.getByLabelText(
      "Number of installments",
    ) as HTMLInputElement;
    expect(count).toHaveValue("3");
    fireEvent.change(screen.getByLabelText("Amount"), {
      target: { value: "100.00" },
    });
    const installmentInput = screen.getByLabelText(
      "Installment (optional)",
    ) as HTMLInputElement;
    expect(installmentInput).toHaveValue("33.33");
    expect(screen.getByText("Suggested installment: $33.33")).toBeVisible();
    fireEvent.change(screen.getByLabelText("First installment (optional)"), {
      target: { value: "2027-01-15" },
    });
    const table = await screen.findByRole("table", {
      name: "Installment schedule",
    });
    const rows = within(table).getAllByRole("row").slice(1);
    expect(rows).toHaveLength(3);
    expect(within(rows[0]!).getByText("Installment 1")).toBeVisible();
    expect(within(rows[0]!).getByText("$33.33")).toBeVisible();
    expect(within(rows[2]!).getByText("$33.34")).toBeVisible();
    fireEvent.change(installmentInput, { target: { value: "30.00" } });
    expect(within(rows[0]!).getByText("$30.00")).toBeVisible();
    expect(within(rows[2]!).getByText("$40.00")).toBeVisible();

    const category = screen.getByLabelText("Category") as HTMLSelectElement;
    await waitFor(() => expect(category).toBeEnabled());
    fireEvent.change(category, { target: { value: CAT_FOOD } });
    fireEvent.change(screen.getByLabelText("Description (optional)"), {
      target: { value: "  Laptop  " },
    });
    fireEvent.click(screen.getByRole("button", { name: "Save movement" }));
    expect(await screen.findByText("Movement saved.")).toBeVisible();
    const posts = postCalls(calls);
    expect(posts).toHaveLength(1);
    expect(posts[0]!.path).toBe(
      `/api/v1/spaces/${SPACE_ID}/accounts/${ACC_CARD}/installment-purchases`,
    );
    expect(JSON.parse(posts[0]!.body)).toEqual({
      amount: "100.00",
      installments: 3,
      firstInstallmentDate: "2027-01-15",
      installment: "30.00",
      categoryId: CAT_FOOD,
      effectiveDate: todayInTimeZone(baseProfile.timeZone),
      description: "Laptop",
    });
    expect(posts[0]!.headers.get("Idempotency-Key")).toBeTruthy();
  });

  it("suggests the informational French installment for a positive rate", async () => {
    const { calls } = await renderAt(
      `/app/movements/new?type=EXPENSE&accountId=${ACC_CARD}`,
    );
    await waitForForm();
    fireEvent.click(screen.getByLabelText("Pay in installments"));
    fireEvent.change(screen.getByLabelText("Amount"), {
      target: { value: "1200.00" },
    });
    fireEvent.change(screen.getByLabelText("Number of installments"), {
      target: { value: "12" },
    });
    fireEvent.change(screen.getByLabelText("Annual rate % (optional)"), {
      target: { value: "12.00" },
    });
    const installmentInput = screen.getByLabelText(
      "Installment (optional)",
    ) as HTMLInputElement;
    expect(installmentInput).toHaveValue("106.62");
    fireEvent.click(screen.getByRole("button", { name: "Save movement" }));
    expect(await screen.findByText("Movement saved.")).toBeVisible();
    const posts = postCalls(calls);
    expect(posts).toHaveLength(1);
    expect(JSON.parse(posts[0]!.body)).toMatchObject({
      amount: "1200.00",
      installments: 12,
      annualRate: "12",
      installment: "106.62",
      effectiveDate: todayInTimeZone(baseProfile.timeZone),
    });
  });

  it("validates the installment count and invalid zero-rate overrides", async () => {
    const { calls } = await renderAt(
      `/app/movements/new?type=EXPENSE&accountId=${ACC_CARD}`,
    );
    await waitForForm();
    fireEvent.click(screen.getByLabelText("Pay in installments"));
    fireEvent.change(screen.getByLabelText("Amount"), {
      target: { value: "100.00" },
    });
    const count = screen.getByLabelText(
      "Number of installments",
    ) as HTMLInputElement;
    fireEvent.change(count, { target: { value: "1" } });
    fireEvent.click(screen.getByRole("button", { name: "Save movement" }));
    expect(
      await screen.findByText(
        "Enter a whole number of installments between 2 and 60.",
      ),
    ).toBeVisible();
    expect(count).toHaveAttribute("aria-invalid", "true");
    await waitFor(() => expect(count).toHaveFocus());
    expect(postCalls(calls)).toHaveLength(0);

    fireEvent.change(count, { target: { value: "3" } });
    const installmentInput = screen.getByLabelText(
      "Installment (optional)",
    ) as HTMLInputElement;
    fireEvent.change(installmentInput, { target: { value: "50.00" } });
    fireEvent.click(screen.getByRole("button", { name: "Save movement" }));
    expect(
      await screen.findByText(
        "Adjust the amount or installment so the installment plan is valid.",
      ),
    ).toBeVisible();
    expect(installmentInput).toHaveAttribute("aria-invalid", "true");
    await waitFor(() => expect(installmentInput).toHaveFocus());
    expect(postCalls(calls)).toHaveLength(0);
  });

  it("returns to a regular expense when installments are disabled", async () => {
    const { calls } = await renderAt(
      `/app/movements/new?type=EXPENSE&accountId=${ACC_CARD}`,
    );
    await waitForForm();
    const toggle = screen.getByLabelText("Pay in installments");
    fireEvent.click(toggle);
    expect(screen.getByLabelText("Number of installments")).toBeInTheDocument();
    fireEvent.click(toggle);
    expect(
      screen.queryByLabelText("Number of installments"),
    ).not.toBeInTheDocument();
    await fillAmountAndSubmit("50.00");
    expect(await screen.findByText("Movement saved.")).toBeVisible();
    const posts = postCalls(calls);
    expect(posts).toHaveLength(1);
    expect(posts[0]!.path).toBe(`/api/v1/spaces/${SPACE_ID}/transactions`);
    expect(JSON.parse(posts[0]!.body)).toMatchObject({
      type: "EXPENSE",
      accountId: ACC_CARD,
      amount: "50.00",
    });
  });
});

it.each([
  { type: "EXPENSE", reload: false },
  { type: "EXPENSE", reload: true },
  { type: "TRANSFER", reload: true },
  { type: "CARD_PAYMENT", reload: true },
])(
  "reuses the key across equivalent amounts after a lost $type response (reload $reload)",
  async ({ type, reload }) => {
    vi.stubGlobal("crypto", webcrypto);
    const path = `/app/movements/new?type=${type}&accountId=${ACC_BANK}`;
    async function fill(amount: string) {
      await waitForForm(type === "EXPENSE" ? "Account" : "From account");
      if (type === "TRANSFER")
        fireEvent.change(screen.getByLabelText("To account"), {
          target: { value: ACC_WALLET },
        });
      if (type === "CARD_PAYMENT")
        fireEvent.change(screen.getByLabelText("Card"), {
          target: { value: ACC_CARD },
        });
      await fillAmountAndSubmit(amount);
    }
    let attempt = 0;
    const first = await renderAt(path, {
      post: (body) =>
        ++attempt === 1
          ? Promise.reject(new TypeError("Failed to fetch"))
          : createdResponse(body),
    });
    await fill("12.3");
    await screen.findByText(
      "We couldn't connect to the service. Check your connection and try again.",
    );
    const original = postCalls(first.calls)[0]!;
    if (reload) cleanup();
    const retry = reload ? await renderAt(path) : first;
    await fill("12.30");
    await screen.findByText("Movement saved.");
    const sent = postCalls(retry.calls).at(-1)!;
    expect(sent.body).toBe(original.body);
    expect(original.headers.get("Idempotency-Key")).toBeTruthy();
    expect(sent.headers.get("Idempotency-Key")).toBe(
      original.headers.get("Idempotency-Key"),
    );
  },
);

it.each([true, false])(
  "allows an expense when event lookup succeeds or fails (success=%s)",
  async (events) => {
    const { calls } = await renderAt(
      `/app/movements/new?accountId=${ACC_BANK}`,
      { events },
    );
    await waitForForm();
    if (events) {
      fireEvent.change(
        await screen.findByLabelText("Event or project (optional)"),
        { target: { value: CAT_FOOD } },
      );
    } else {
      await waitFor(() =>
        expect(calls.some((c) => c.path.includes("/event-budgets"))).toBe(true),
      );
      expect(screen.queryByLabelText("Event or project (optional)")).toBeNull();
    }
    await fillAmountAndSubmit("1.25");
    await waitFor(() => expect(postCalls(calls)).toHaveLength(1));
    expect(JSON.parse(postCalls(calls)[0]!.body).eventBudgetId).toBe(
      events ? CAT_FOOD : undefined,
    );
  },
);

it("keeps the selected event in a lost-response retry after it leaves the active list", async () => {
  vi.stubGlobal("crypto", webcrypto);
  let attempt = 0;
  const { calls, router } = await renderAt(
    `/app/movements/new?accountId=${ACC_BANK}`,
    {
      events: true,
      post: (body) =>
        ++attempt === 1
          ? Promise.reject(new TypeError("Failed to fetch"))
          : createdResponse(body),
    },
  );
  await waitForForm();
  fireEvent.change(
    await screen.findByLabelText("Event or project (optional)"),
    { target: { value: CAT_FOOD } },
  );
  await fillAmountAndSubmit("1.25");
  const retry = await screen.findByRole("button", { name: "Try again" });
  act(() => {
    router.options.context.queryClient.setQueryData(
      eventListKey(SPACE_ID, "ACTIVE"),
      { budgets: [] },
    );
  });
  await screen.findByText(/The selected event is no longer active/);
  fireEvent.click(retry);
  await screen.findByText("Movement saved.");
  const [first, second] = postCalls(calls);
  expect(JSON.parse(first!.body).eventBudgetId).toBe(CAT_FOOD);
  expect(second!.body).toBe(first!.body);
  expect(second!.headers.get("Idempotency-Key")).toBe(
    first!.headers.get("Idempotency-Key"),
  );
});
