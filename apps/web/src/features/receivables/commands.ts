import { invalidateSpaceFinance } from "../../lib/queries/finance";
import { apiClient, unwrap } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import type { QueryClient } from "@tanstack/react-query";
import {
  receivableCollectionsPath,
  receivableLendingsPath,
  receivablePath,
} from "../../lib/queries/receivables";

export async function recordReceivableCollection(
  spaceId: string,
  accountId: string,
  body: ApiSchemas["ReceivableCollectionRequest"],
  key: string,
): Promise<ApiSchemas["Movement"]> {
  return unwrap(
    await apiClient.POST(receivableCollectionsPath, {
      params: {
        path: { spaceId, accountId },
        header: { "Idempotency-Key": key },
      },
      body,
    }),
  );
}

export async function recordReceivableLending(
  spaceId: string,
  accountId: string,
  body: ApiSchemas["ReceivableLendingRequest"],
  key: string,
): Promise<ApiSchemas["Movement"]> {
  return unwrap(
    await apiClient.POST(receivableLendingsPath, {
      params: {
        path: { spaceId, accountId },
        header: { "Idempotency-Key": key },
      },
      body,
    }),
  );
}

export async function updateReceivable(
  spaceId: string,
  accountId: string,
  body: ApiSchemas["PatchReceivableRequest"],
): Promise<ApiSchemas["Receivable"]> {
  return unwrap(
    await apiClient.PATCH(receivablePath, {
      params: { path: { spaceId, accountId } },
      body,
    }),
  );
}

export function invalidateReceivableFinance(
  queryClient: QueryClient,
  spaceId: string,
) {
  return invalidateSpaceFinance(queryClient, spaceId);
}
