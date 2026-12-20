import { ApiError, apiClient, unwrap } from "@amuniva/api-client";
import { useQueryClient } from "@tanstack/react-query";
import type { QueryClient } from "@tanstack/react-query";
import { errorMessage } from "../../lib/errors";
import type { Message } from "../../lib/messages";
import { forgetPending, pendingKey } from "../../lib/pending-attempts";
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

// Everything a command can change: the household projection, the actor's
// inbox and the actor's personal ledger (balances, activity, dashboard).
export function invalidateSharedExpenses(client: QueryClient, spaceId: string) {
  return Promise.all([
    client.invalidateQueries({
      queryKey: sharedExpenseKeys.household(spaceId),
    }),
    client.invalidateQueries({ queryKey: sharedExpenseKeys.inbox }),
    client.invalidateQueries({ queryKey: ["finance"] }),
  ]);
}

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

// Maps an API failure to a user message. Contract codes that the OpenAPI
// ErrorCode enum does not list yet (FUNDING_ACCOUNT_ARCHIVED,
// SHARED_EXPENSE_STATE_CONFLICT, SHARED_EXPENSE_REVERSAL_REQUIRED) are
// compared as plain strings.
export function sharedExpenseError(error: unknown): Message {
  if (error instanceof ApiError) {
    const code: string = error.code;
    switch (code) {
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

export function idempotencyReused(error: unknown): boolean {
  return error instanceof ApiError && error.code === "IDEMPOTENCY_KEY_REUSED";
}

// One stable Idempotency-Key per pending attempt. The attempt outlives the
// dialog: if the response is lost and the person closes and reopens the form,
// resending the same payload reuses the key so the server replays instead of
// creating a second resource. A different payload starts a new attempt.
export function useIdempotencyKeys(
  userId: string | undefined,
  spaceId: string,
) {
  const client = useQueryClient();
  const scope = `${userId ?? ""}/${spaceId}`;
  return {
    keyFor: (target: string, payload: unknown) =>
      pendingKey(client, scope, target, payload),
    forget: (target: string) => forgetPending(client, scope, target),
  };
}

export const registerTarget = "register";
export const commandTarget = (expenseId: string, action: string) =>
  `command:${expenseId}:${action}`;
