import { apiClient, unwrap, type ApiSchemas } from "@amuniva/api-client";
import { accountPath, accountsPath } from "../queries/accounts";
type AccountPath = { spaceId: string; accountId: string };

export async function correctOpening(
  path: AccountPath,
  openingBalance: string,
  key: string,
) {
  return unwrap(
    await apiClient.POST(`${accountPath}/opening-balance-correction`, {
      params: { path, header: { "Idempotency-Key": key } },
      body: { openingBalance },
    }),
  );
}

export async function patchAccount(
  path: AccountPath,
  body: ApiSchemas["PatchAccountRequest"],
) {
  return unwrap(
    await apiClient.PATCH(accountPath, {
      params: { path },
      body,
    }),
  );
}

export async function createAccount(
  spaceId: string,
  body: ApiSchemas["CreateAccountRequest"],
  key: string,
) {
  return unwrap(
    await apiClient.POST(accountsPath, {
      params: { path: { spaceId }, header: { "Idempotency-Key": key } },
      body,
    }),
  );
}

export async function adjustBalance(
  spaceId: string,
  accountId: string,
  body: ApiSchemas["BalanceAdjustmentRequest"],
  key: string,
) {
  return unwrap(
    await apiClient.POST(
      "/api/v1/spaces/{spaceId}/accounts/{accountId}/balance-adjustment",
      {
        body,
        params: {
          path: { spaceId, accountId },
          header: { "Idempotency-Key": key },
        },
      },
    ),
  );
}

export async function setArchived(
  spaceId: string,
  accountId: string,
  archive: boolean,
) {
  return unwrap(
    await apiClient.POST(
      archive
        ? "/api/v1/spaces/{spaceId}/accounts/{accountId}/archive"
        : "/api/v1/spaces/{spaceId}/accounts/{accountId}/reactivate",
      { params: { path: { spaceId, accountId } } },
    ),
  );
}
