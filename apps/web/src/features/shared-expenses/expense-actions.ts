import type {
  AllocationStatus,
  SharedExpense,
  SharedExpenseStatus,
} from "../../lib/queries/shared-expenses";
import type { Message } from "../../lib/messages";

export type ExpenseAction =
  | "CONFIRM_PAYER"
  | "REJECT_PAYER"
  | "ACCEPT"
  | "REJECT"
  | "VOID"
  | "CONFIRM_VOID";

// Mirrors the server rules (ADR-017, ADR-049) so the UI only offers actions
// the actor can take. The server still authorizes every command.
//
// While the payer has not answered, whoever registered the expense on their
// behalf can also void it.
export function availableActions(
  expense: Pick<
    SharedExpense,
    | "status"
    | "payerId"
    | "registeredById"
    | "allocations"
    | "allowedSettlementActions"
  >,
  selfId: string | undefined,
): ExpenseAction[] {
  if (!selfId) return [];
  const voidActions = expense.allowedSettlementActions.includes("VOID")
    ? ["VOID" as const]
    : [];
  const isPayer = expense.payerId === selfId;
  const mine = expense.allocations.find(({ userId }) => userId === selfId);
  switch (expense.status) {
    case "PENDING_PAYER":
      if (isPayer) return ["CONFIRM_PAYER", "REJECT_PAYER", ...voidActions];
      return expense.registeredById === selfId ? voidActions : [];
    case "CONFIRMED":
      if (isPayer) return voidActions;
      return mine?.status === "PENDING" ? ["ACCEPT", "REJECT"] : [];
    case "DISPUTED":
      return isPayer ? voidActions : [];
    case "VOIDING":
      return !isPayer && mine?.status === "VOID_PENDING"
        ? ["CONFIRM_VOID"]
        : [];
    case "REJECTED":
    case "VOIDED":
      return [];
  }
}

export const actionLabel: Record<ExpenseAction, Message> = {
  CONFIRM_PAYER: "sharedConfirmPayer",
  REJECT_PAYER: "sharedRejectPayer",
  ACCEPT: "sharedAccept",
  REJECT: "sharedReject",
  VOID: "sharedVoid",
  CONFIRM_VOID: "sharedConfirmVoid",
};

export const dangerActions: ReadonlySet<ExpenseAction> = new Set([
  "REJECT_PAYER",
  "REJECT",
  "VOID",
]);

export const statusLabel: Record<SharedExpenseStatus, Message> = {
  PENDING_PAYER: "sharedStatusPendingPayer",
  CONFIRMED: "sharedStatusConfirmed",
  REJECTED: "sharedStatusRejected",
  DISPUTED: "sharedStatusDisputed",
  VOIDING: "sharedStatusVoiding",
  VOIDED: "sharedStatusVoided",
};

export const statusTone: Record<
  SharedExpenseStatus,
  "wait" | "ok" | "bad" | "muted"
> = {
  PENDING_PAYER: "wait",
  CONFIRMED: "ok",
  REJECTED: "bad",
  DISPUTED: "bad",
  VOIDING: "wait",
  VOIDED: "muted",
};

export const allocationLabel: Record<AllocationStatus, Message> = {
  PENDING: "sharedAllocationPending",
  PAYER: "sharedAllocationPayer",
  ACCEPTED: "sharedAllocationAccepted",
  REJECTED: "sharedAllocationRejected",
  CLOSED: "sharedAllocationClosed",
  VOID_PENDING: "sharedAllocationVoidPending",
  VOIDED: "sharedAllocationVoided",
};

export const allocationTone: Record<
  AllocationStatus,
  "wait" | "ok" | "bad" | "muted"
> = {
  PENDING: "wait",
  PAYER: "ok",
  ACCEPTED: "ok",
  REJECTED: "bad",
  CLOSED: "muted",
  VOID_PENDING: "wait",
  VOIDED: "muted",
};

export const methodLabel = {
  EQUAL: "sharedMethodEqual",
  PERCENT: "sharedMethodPercent",
  AMOUNTS: "sharedMethodAmounts",
} as const satisfies Record<SharedExpense["splitMethod"], Message>;

export function signedExpenseShare(
  expense: Pick<SharedExpense, "deltaMinor">,
  amount: string,
) {
  return expense.deltaMinor?.startsWith("-")
    ? (-BigInt(amount)).toString()
    : amount;
}
