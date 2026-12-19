import { apiClient, unwrap } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import type {
  CreateInstallmentPurchaseRequest,
  CreateMovementRequest,
} from "./payload";

export type Movement = ApiSchemas["Movement"];

export async function createMovement(
  spaceId: string,
  body: CreateMovementRequest,
  idempotencyKey: string,
): Promise<Movement> {
  return unwrap(
    await apiClient.POST("/api/v1/spaces/{spaceId}/transactions", {
      params: {
        path: { spaceId },
        header: { "Idempotency-Key": idempotencyKey },
      },
      body,
    }),
  );
}

export async function createInstallmentPurchase(
  spaceId: string,
  cardId: string,
  body: CreateInstallmentPurchaseRequest,
  idempotencyKey: string,
): Promise<Movement> {
  return unwrap(
    await apiClient.POST(
      "/api/v1/spaces/{spaceId}/accounts/{accountId}/installment-purchases",
      {
        params: {
          path: { spaceId, accountId: cardId },
          header: { "Idempotency-Key": idempotencyKey },
        },
        body,
      },
    ),
  );
}
