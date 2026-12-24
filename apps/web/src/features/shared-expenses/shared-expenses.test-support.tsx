import { setTestFetch } from "../movement-form/test-request";
import type { ApiSchemas } from "@amuniva/api-client";
import type { QueryClient } from "@tanstack/react-query";
import { createMemoryHistory } from "@tanstack/react-router";
import { renderRoute } from "../../render-route.test-support";
import { makeRouter } from "../../router";

export const householdId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a0";
export const personalId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a1";
export const alex = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a2";
export const sam = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a3";
export const expenseId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a4";
export const accountId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a5";
export const groceries = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a6";
export const root = `/api/v1/spaces/${householdId}`;
export const timeZone = "America/El_Salvador";

export type Expense = ApiSchemas["HouseholdSharedExpense"];
type Write = {
  method: string;
  path: string;
  key: string | null;
  body: unknown;
};

export function expense(overrides: Partial<Expense> = {}): Expense {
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

export function failure(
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
  hidden?: boolean;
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
  additionalMember?: ApiSchemas["HouseholdMember"];
  departedCounterparty?: boolean;
  secondAdmin?: boolean;
  balances?: ApiSchemas["HouseholdPairBalance"][];
  payments?: ApiSchemas["HouseholdReimbursement"][];
  expenses?: Expense[];
  events?: Pick<ApiSchemas["EventBudget"], "id" | "name">[];
  inbox?: ApiSchemas["SharedExpenseInbox"]["items"];
  inboxPage?: (before: string | null) => Response | Promise<Response>;
  rule?: ApiSchemas["HouseholdDefaultSplitRule"];
  // Active accounts of the personal space; defaults to one bank account and
  // one receivable (not eligible to pay).
  accounts?: Array<{
    id: string;
    name: string;
    type: string;
    status?: string;
    creditCard?: { color: ApiSchemas["CardColor"] };
  }>;
  respond?: (write: Write, attempt: number) => Response | undefined;
};

export const reads: string[] = [];

export async function show(options: Options) {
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
  if (options.additionalMember) members.push(options.additionalMember);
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
            hideAmountsByDefault: options.hidden,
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
        case `/api/v1/spaces/${personalId}/shared-expense-activity/${expenseId}/funding`:
          return Response.json({ accountId, categoryId: groceries });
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
        case root + "/event-budgets":
          return Response.json({ budgets: options.events ?? [] });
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
  await renderRoute(router);
  return writes;
}
