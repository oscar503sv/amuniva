import { setTestFetch } from "./test-request";
import { createMemoryHistory } from "@tanstack/react-router";
import { renderRoute } from "../../render-route.test-support";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, vi } from "vitest";
import type { Profile } from "../../lib/api";
import { makeRouter } from "../../router";
import { todayInTimeZone } from "../../lib/effective-date";
export const SPACE_ID = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a0";
export const ACC_WALLET = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a1";
export const ACC_BANK = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a2";
export const ACC_CARD = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a3";
const ACC_LOAN = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a4";
const ACC_ARCHIVED = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a5";
export const CAT_FOOD = "0193d88a-a633-739d-997a-f41a630af065";
export const CAT_ARCHIVED = "0193d88a-a633-739d-997a-f41a630af066";
export const CAT_SALARY = "0193d88a-a633-739d-997a-f41a630af067";

export const baseProfile: Profile = {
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

export type PostHandler = (
  body: string,
  headers: Headers,
  path: string,
) => Response | Promise<Response>;

function setupFetch(
  options: {
    profile?: Partial<Profile>;
    post?: PostHandler;
    events?: boolean | (() => Response);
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
        if (typeof options.events === "function") return options.events();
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

export function createdResponse(body: string, responseHeaders?: HeadersInit) {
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

export const postCalls = (calls: RecordedCall[]) =>
  calls.filter((call) => call.method === "POST");

export async function renderAt(
  path: string,
  options: {
    profile?: Partial<Profile>;
    post?: PostHandler;
    events?: boolean | (() => Response);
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

export async function waitForForm(accountLabel = "Account") {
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

export async function fillAmountAndSubmit(amount: string) {
  fireEvent.change(screen.getByLabelText("Amount"), {
    target: { value: amount },
  });
  fireEvent.click(screen.getByRole("button", { name: "Save movement" }));
}
