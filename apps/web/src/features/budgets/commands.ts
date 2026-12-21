import type { QueryClient } from "@tanstack/react-query";
import { personalWrite } from "../../lib/idempotent-write";
import { errorMessage } from "../../lib/errors";
import { ApiError, apiClient, unwrap } from "@amuniva/api-client";
import type { Message } from "../../lib/messages";
import {
  allocationPath,
  budgetPath,
  budgetsPath,
} from "../../lib/queries/budgets";

export type BudgetCommand =
  | { kind: "create"; period: string; copy: boolean }
  | { kind: "limit"; budgetId: string; amount: string | null }
  | { kind: "assign"; budgetId: string; categoryId: string; amount: string }
  | { kind: "remove"; budgetId: string; categoryId: string }
  | { kind: "delete"; budgetId: string };

export async function writeBudget(
  client: QueryClient,
  spaceId: string,
  command: BudgetCommand,
) {
  if (command.kind === "create") {
    const body = { period: command.period, copyFromPrevious: command.copy };
    await personalWrite(
      client,
      spaceId,
      `budget:${command.period}`,
      body,
      async (key) =>
        unwrap(
          await apiClient.POST(budgetsPath, {
            params: { path: { spaceId }, header: { "Idempotency-Key": key } },
            body,
          }),
        ),
    );
    return;
  }

  const path = { spaceId, budgetId: command.budgetId };
  switch (command.kind) {
    case "limit":
      await unwrap(
        await apiClient.PATCH(budgetPath, {
          params: { path },
          body: { totalLimit: command.amount },
        }),
      );
      break;
    case "assign":
      await unwrap(
        await apiClient.PUT(allocationPath, {
          params: { path: { ...path, categoryId: command.categoryId } },
          body: { amount: command.amount },
        }),
      );
      break;
    case "remove":
      await unwrap(
        await apiClient.DELETE(allocationPath, {
          params: { path: { ...path, categoryId: command.categoryId } },
        }),
      );
      break;
    case "delete":
      await unwrap(await apiClient.DELETE(budgetPath, { params: { path } }));
  }
}

export function budgetError(error: unknown): {
  message: Message;
  field?: "amount" | "category";
} {
  if (!(error instanceof ApiError)) return { message: errorMessage(error) };
  if (error.status === 404) return { message: "budgetMissing" };
  if (error.status === 429) return { message: "rateLimited" };
  if (error.status === 409) {
    if (error.code === "BUDGET_PERIOD_EXISTS")
      return { message: "budgetExists" };
    if (error.code === "IDEMPOTENCY_KEY_REUSED")
      return { message: "budgetKeyConflict" };
  }
  if (error.status === 400) {
    const fields = error.details.fields;
    if (Array.isArray(fields)) {
      if (fields.includes("period")) return { message: "budgetInvalidPeriod" };
      if (fields.includes("categoryId"))
        return { message: "budgetInvalidCategory", field: "category" };
      if (fields.includes("amount") || fields.includes("totalLimit")) {
        return { message: "budgetInvalidAmount", field: "amount" };
      }
    }
    return { message: "invalidInput" };
  }
  return { message: errorMessage(error) };
}
