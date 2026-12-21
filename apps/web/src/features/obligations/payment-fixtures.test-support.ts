import type { ApiSchemas } from "@amuniva/api-client";
import { addDays } from "../../lib/obligation-dates";

export const spaceId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a0";
export const wallet = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a1";
export const card = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a2";
export const food = "0193d88a-9e4b-7ade-9856-a9c7ba23e6a3";
const rentId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6b1";
export const internetId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6b2";
const mobileId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6b4";
const gymId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6b3";
const occOverdue = "0193d88a-9e4b-7ade-9856-a9c7ba23e6c1";
export const occToday = "0193d88a-9e4b-7ade-9856-a9c7ba23e6c2";
export const occWeek = "0193d88a-9e4b-7ade-9856-a9c7ba23e6c3";
const occMonth = "0193d88a-9e4b-7ade-9856-a9c7ba23e6c4";
const occLater = "0193d88a-9e4b-7ade-9856-a9c7ba23e6c5";
export const linkedMovementId = "0193d88a-9e4b-7ade-9856-a9c7ba23e6e7";
export const occPaid = "0193d88a-9e4b-7ade-9856-a9c7ba23e6c6";
const occSkipped = "0193d88a-9e4b-7ade-9856-a9c7ba23e6c7";
export const coCard = "0193d88a-9e4b-7ade-9856-a9c7ba23e6d8";
export const coCard2 = "0193d88a-9e4b-7ade-9856-a9c7ba23e6d9";
export const occCardDue = "0193d88a-9e4b-7ade-9856-a9c7ba23e6ca";
export const occCardPlans = "0193d88a-9e4b-7ade-9856-a9c7ba23e6cb";
export const base = `/api/v1/spaces/${spaceId}`;
export const summaryPath = base + "/obligation-occurrences/summary";
export const today = "2026-12-17";
export const defaultFrom = addDays(today, -275);
export const defaultTo = addDays(today, 90);

export const account: ApiSchemas["Account"] = {
  id: wallet,
  name: "Wallet",
  type: "CASH",
  class: "ASSET",
  status: "ACTIVE",
  balance: "500.00",
  available: "500.00",
  earmarked: "0.00",
  earmarksOverdrawn: false,
  openingBalanceEditable: false,
  currency: "USD",
  includeInOverview: true,
  creditCard: null,
  installments: null,
  paymentObligationId: null,
  createdAt: "2026-01-01T00:00:00Z",
};
export const cardAccount: ApiSchemas["Account"] = {
  ...account,
  id: card,
  name: "Card",
  type: "CREDIT_CARD",
  class: "LIABILITY",
  balance: "0.00",
  creditCard: {
    color: "plum",
    limit: "1000.00",
    statementDay: 5,
    paymentDueDay: 20,
  },
};
export const categories: ApiSchemas["Category"][] = [
  { id: food, name: "Food", kind: "EXPENSE", active: true },
];

export function obligation(
  id: string,
  name: string,
  expectedAmount: string,
  overrides: Partial<ApiSchemas["Obligation"]> = {},
): ApiSchemas["Obligation"] {
  return {
    id,
    name,
    currency: "USD",
    expectedAmount,
    categoryId: food,
    suggestedAccountId: wallet,
    loanAccountId: null,
    cardAccountId: null,
    recurrence: { frequency: "MONTHLY", interval: 1, dayOfMonth: 17 },
    startDate: "2026-01-01",
    endDate: null,
    status: "ACTIVE",
    reminderEnabled: false,
    reminderDays: null,
    createdAt: "2026-01-01T00:00:00Z",
    updatedAt: "2026-01-01T00:00:00Z",
    ...overrides,
  };
}

export function occurrence(
  id: string,
  obligationId: string,
  dueDate: string,
  expectedAmount: string,
  overrides: Partial<ApiSchemas["ObligationOccurrence"]> = {},
): ApiSchemas["ObligationOccurrence"] {
  return {
    id,
    obligationId,
    dueDate,
    expectedAmount,
    currency: "USD",
    status: "PENDING",
    transactionId: null,
    paidAmount: null,
    paidAt: null,
    cardAccountId:
      obligationId === coCard || obligationId === coCard2 ? card : null,
    loanAccountId: null,
    cardInstallmentsDue: null,
    ...overrides,
  };
}

export function baseObligations(): ApiSchemas["Obligation"][] {
  return [
    obligation(rentId, "Rent", "900.00"),
    obligation(internetId, "Internet", "45.50"),
    obligation(mobileId, "Mobile", "45.50"),
    obligation(gymId, "Gym", "30.00", {
      recurrence: { frequency: "WEEKLY", interval: 1, dayOfWeek: 7 },
    }),
  ];
}

export function baseOccurrences(): ApiSchemas["ObligationOccurrence"][] {
  return [
    occurrence(occOverdue, rentId, "2026-12-16", "900.00"),
    occurrence(occToday, internetId, "2026-12-17", "45.50"),
    occurrence(occWeek, gymId, "2026-12-20", "30.00"),
    occurrence(occMonth, mobileId, "2027-01-10", "45.50"),
    occurrence(occLater, rentId, "2027-03-15", "900.00"),
    occurrence(occPaid, internetId, "2026-12-10", "45.50", {
      status: "PAID",
      transactionId: linkedMovementId,
      paidAmount: "45.50",
      paidAt: "2026-12-10T12:00:00Z",
    }),
    occurrence(occSkipped, internetId, "2026-12-11", "30.00", {
      status: "SKIPPED",
    }),
  ];
}

export function movement(
  id: string,
  type: ApiSchemas["Movement"]["type"],
  amount: string,
  description: string | null,
  overrides: Partial<ApiSchemas["Movement"]> = {},
): ApiSchemas["Movement"] {
  return {
    id,
    type,
    accountId: wallet,
    counterAccountId: type === "CARD_PAYMENT" ? card : null,
    categoryId: type === "EXPENSE" ? food : null,
    amount,
    currency: "USD",
    effectiveDate: "2026-12-15",
    description,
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
