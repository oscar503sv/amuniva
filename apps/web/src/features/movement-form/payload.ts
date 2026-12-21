import type { MoneyString } from "../../lib/money";
import type { ApiSchemas } from "@amuniva/api-client";

export type MovementType = ApiSchemas["CreateMovementRequest"]["type"];
export type CreateMovementRequest = ApiSchemas["CreateMovementRequest"];
export type CreateInstallmentPurchaseRequest =
  ApiSchemas["CreateInstallmentPurchaseRequest"];

export const MOVEMENT_TYPES: readonly MovementType[] = [
  "EXPENSE",
  "INCOME",
  "TRANSFER",
  "CARD_PAYMENT",
];

export function isMovementType(value: unknown): value is MovementType {
  return (
    typeof value === "string" &&
    (MOVEMENT_TYPES as readonly string[]).includes(value)
  );
}

export type MovementValues = {
  type: MovementType;
  accountId: string;
  counterAccountId: string;
  categoryId: string;
  amount: string;
  effectiveDate: string;
  description: string;
};

export function buildMovementPayload(
  values: MovementValues,
  canonicalAmount: MoneyString,
): CreateMovementRequest {
  const payload: CreateMovementRequest = {
    type: values.type,
    accountId: values.accountId,
    amount: canonicalAmount,
    effectiveDate: values.effectiveDate,
  };

  if (values.type === "TRANSFER" || values.type === "CARD_PAYMENT") {
    payload.counterAccountId = values.counterAccountId;
  } else if (values.categoryId) {
    payload.categoryId = values.categoryId;
  }

  const description = values.description.trim().normalize("NFC");
  if (description) payload.description = description;

  return payload;
}
