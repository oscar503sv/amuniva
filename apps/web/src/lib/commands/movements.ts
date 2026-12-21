import { movementDetailPath } from "../queries/transactions";
import { apiClient, unwrap } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
type CreateMovementRequest = ApiSchemas["CreateMovementRequest"];
type CreateInstallmentPurchaseRequest =
  ApiSchemas["CreateInstallmentPurchaseRequest"];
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

export async function patchMovement(
  spaceId: string,
  transactionId: string,
  body: ApiSchemas["MovementPatch"],
) {
  return unwrap(
    await apiClient.PATCH(movementDetailPath, {
      params: { path: { spaceId, transactionId } },
      body,
    }),
  );
}

export async function reverseMovement(
  spaceId: string,
  transactionId: string,
  key: string,
) {
  return unwrap(
    await apiClient.POST(
      "/api/v1/spaces/{spaceId}/transactions/{transactionId}/reversal",
      {
        params: {
          path: { spaceId, transactionId },
          header: {
            "Idempotency-Key": key,
          },
        },
      },
    ),
  );
}
