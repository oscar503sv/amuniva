import type { QueryClient } from "@tanstack/react-query";
import { personalWrite } from "../idempotent-write";
import { errorMessage } from "../errors";
import { ApiError, apiClient, unwrap } from "@amuniva/api-client";
import type { Message } from "../messages";
import {
  householdBudgetsPath,
  householdBudgetPath,
  householdAllocationPath,
  householdExpensePath,
  allocationPath,
  budgetPath,
  budgetsPath,
} from "../queries/budgets";

export type BudgetCommand =
  | { kind: "create"; period: string; copy: boolean }
  | { kind: "limit"; budgetId: string; amount: string | null }
  | { kind: "assign"; budgetId: string; categoryId: string; amount: string }
  | { kind: "remove"; budgetId: string; categoryId: string }
  | { kind: "delete"; budgetId: string }
  | {
      kind: "classify";
      budgetId: string;
      expenseId: string;
      categoryId: string | null;
    };

export async function writeBudget(
  client: QueryClient,
  spaceId: string,
  command: BudgetCommand,
  household?: { version?: string },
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
          await apiClient.POST(household ? householdBudgetsPath : budgetsPath, {
            params: { path: { spaceId }, header: { "Idempotency-Key": key } },
            body,
          }),
        ),
    );
    return;
  }

  const path = { spaceId, budgetId: command.budgetId };
  if (household) {
    if (!household.version) throw new Error("Missing household budget version");
    const header = { "Budget-Version": household.version };
    switch (command.kind) {
      case "limit":
        await unwrap(
          await apiClient.PATCH(householdBudgetPath, {
            params: { path, header },
            body: { totalLimit: command.amount },
          }),
        );
        return;
      case "delete":
        await unwrap(
          await apiClient.DELETE(householdBudgetPath, {
            params: { path, header },
          }),
        );
        return;
      case "assign":
        await unwrap(
          await apiClient.PUT(householdAllocationPath, {
            params: {
              path: { ...path, categoryId: command.categoryId },
              header,
            },
            body: { amount: command.amount },
          }),
        );
        return;
      case "remove":
        await unwrap(
          await apiClient.DELETE(householdAllocationPath, {
            params: {
              path: { ...path, categoryId: command.categoryId },
              header,
            },
          }),
        );
        return;
      case "classify":
        await unwrap(
          await apiClient.PUT(householdExpensePath, {
            params: { path: { ...path, expenseId: command.expenseId }, header },
            body: { categoryId: command.categoryId },
          }),
        );
        return;
    }
  }
  switch (command.kind) {
    case "classify":
      throw new Error("Household budget required");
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
