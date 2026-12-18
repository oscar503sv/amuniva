import { apiClient, unwrap } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import type { CreateMovementRequest } from "./payload";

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
