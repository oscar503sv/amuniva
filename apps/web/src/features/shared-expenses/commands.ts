import type { ApiSchemas } from "@amuniva/api-client";
import type { ExpenseAction } from "./expense-actions";
import { ApiError, apiClient, unwrap } from "@amuniva/api-client";
import { useQueryClient } from "@tanstack/react-query";
import type { QueryClient } from "@tanstack/react-query";
import { personalBalancesKey, settlementKey } from "../settlements/queries";
import { errorMessage, missingResource } from "../../lib/errors";
import type { Message } from "../../lib/messages";
import { spacesKey } from "../../lib/queries/spaces";
import { idempotentWrite } from "../../lib/idempotent-write";
import {
  defaultSplitPath,
  sharedExpenseCommandsPath,
  sharedExpenseKeys,
  sharedExpensesPath,
} from "../../lib/queries/shared-expenses";
import type {
  DefaultSplitRule,
  SharedExpenseCommand,
  SharedExpenseRegistration,
} from "../../lib/queries/shared-expenses";

export async function registerSharedExpense(
  spaceId: string,
  key: string,
  body: SharedExpenseRegistration,
): Promise<string> {
  const { id } = await unwrap(
    await apiClient.POST(sharedExpensesPath, {
      params: { path: { spaceId }, header: { "Idempotency-Key": key } },
      body,
    }),
  );
  return id;
}

export async function commandSharedExpense(
  spaceId: string,
  expenseId: string,
  key: string,
  body: SharedExpenseCommand,
): Promise<string> {
  const { id } = await unwrap(
    await apiClient.POST(sharedExpenseCommandsPath, {
      params: {
        path: { spaceId, expenseId },
        header: { "Idempotency-Key": key },
      },
      body,
    }),
  );
  return id;
}

export async function saveDefaultSplit(
  spaceId: string,
  rule: DefaultSplitRule,
): Promise<void> {
  await unwrap(
    await apiClient.PUT(defaultSplitPath, {
      params: { path: { spaceId } },
      body: rule,
    }),
  );
}

type Impact = "expense" | "balances" | "ledger";

export function commandImpact(action: ExpenseAction): Impact {
  switch (action) {
    case "REJECT_PAYER":
      return "expense";
    case "REJECT":
      return "balances"; // A dispute changes the shared projection.
    default:
      return "ledger";
  }
}

// A reimbursement can affect several expenses. Refresh household lists and
// details, but leave unrelated households and the default split rule alone.
export function invalidateSharedExpenses(
  client: QueryClient,
  spaceId: string,
  impact: Impact,
) {
  const keys: (readonly string[])[] = [
    sharedExpenseKeys.list(spaceId),
    [...sharedExpenseKeys.household(spaceId), "detail"],
    sharedExpenseKeys.inbox,
  ];
  if (impact !== "expense")
    keys.push(
      sharedExpenseKeys.contributions(spaceId),
      settlementKey(spaceId),
      personalBalancesKey,
    );
  const invalidations = keys.map((queryKey) =>
    client.invalidateQueries({ queryKey }),
  );
  if (impact === "ledger") {
    const personalId = client
      .getQueryData<ApiSchemas["Space"][]>(spacesKey)
      ?.find(
        (space) => space.kind === "PERSONAL" && space.role === "OWNER",
      )?.id;
    // The personal inbox also works after leaving a household. If the
    // spaces query is unavailable, expire only the affected projections
    // in this session, without refetching an unidentified space.
    invalidations.push(
      client.invalidateQueries({
        queryKey: personalId ? ["finance", personalId] : ["finance"],
        predicate: ({ queryKey }) => ledgerProjections.has(queryKey[2]),
        refetchType: personalId ? "active" : "none",
      }),
    );
  }
  return Promise.all(invalidations);
}

// Goal earmarks expose an overdrawn flag derived from account balances.
const ledgerProjections = new Set<unknown>([
  "accounts",
  "transactions",
  "transaction",
  "budgets",
  "goals",
]);

const fieldMessages: Record<string, Message | undefined> = {
  expenseDate: "sharedErrDateFuture",
  totalMinor: "sharedErrAmount",
  description: "sharedErrDescription",
  payerId: "sharedErrPayer",
  accountId: "sharedAccountUnavailable",
  categoryId: "sharedCategoryUnavailable",
  members: "sharedErrParticipants",
};

export type FieldName =
  | "description"
  | "amount"
  | "date"
  | "payer"
  | "account"
  | "category"
  | "participants";

const serverFields: Record<string, FieldName | undefined> = {
  description: "description",
  totalMinor: "amount",
  expenseDate: "date",
  payerId: "payer",
  accountId: "account",
  categoryId: "category",
  members: "participants",
};

// Field-level problems reported by the server (VALIDATION_FAILED), keyed by
// the control that should show them. Empty when the error has no field.
export function serverFieldErrors(
  error: unknown,
): Partial<Record<FieldName, Message>> {
  const result: Partial<Record<FieldName, Message>> = {};
  for (const field of validationFields(error)) {
    const name = serverFields[field];
    const message = fieldMessages[field];
    if (name && message) result[name] = message;
  }
  return result;
}

export function validationFields(error: unknown): string[] {
  if (!(error instanceof ApiError) || error.code !== "VALIDATION_FAILED")
    return [];
  const fields = error.details.fields;
  return Array.isArray(fields) ? fields : [];
}

// Maps an API failure to a user message.
export function sharedExpenseError(error: unknown): Message {
  if (error instanceof ApiError) {
    switch (error.code) {
      case "INSUFFICIENT_CASH":
        return "sharedInsufficientCash";
      case "FUNDING_ACCOUNT_ARCHIVED":
        return "sharedFundingArchived";
      case "SHARED_EXPENSE_REVERSAL_REQUIRED":
        return "sharedReversalRequired";
      case "SHARED_EXPENSE_STATE_CONFLICT":
        return "sharedStateConflict";
      case "RECEIVABLE_OVERPAYMENT":
        return "sharedOverpayment";
      case "IDEMPOTENCY_KEY_REUSED":
        return "sharedIdempotency";
      case "VALIDATION_FAILED": {
        for (const field of validationFields(error)) {
          const message = fieldMessages[field];
          if (message) return message;
        }
        return "invalidInput";
      }
    }
  }
  return errorMessage(error);
}

// One stable Idempotency-Key per pending attempt. The attempt outlives the
// dialog and a reload when tab storage is available. If the response is lost,
// resending the same payload reuses the key so the server replays instead of
// creating a second resource. A different payload starts a new attempt.
export function useIdempotentExpenseWrite(
  userId: string | undefined,
  spaceId: string,
) {
  const client = useQueryClient();
  const scope = `${userId}/${spaceId}`;
  return async function submit<T>(
    target: string,
    payload: unknown,
    send: (key: string) => Promise<T>,
  ): Promise<T> {
    if (!userId) throw new Error("Missing household member identity");
    try {
      return await idempotentWrite(client, scope, target, payload, send);
    } catch (error) {
      if (missingResource(error))
        void client.invalidateQueries({ queryKey: spacesKey });
      throw error;
    }
  };
}

export const registerTarget = "register";
export const commandTarget = (expenseId: string, action: string) =>
  `command:${expenseId}:${action}`;
