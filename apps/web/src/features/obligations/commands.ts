import { personalWrite } from "../../lib/idempotent-write";
import { errorMessage } from "../../lib/errors";
import { invalidateSpaceFinance } from "../../lib/queries/finance";
import { ApiError, apiClient, unwrap } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import type { QueryClient } from "@tanstack/react-query";
import type { Message } from "../../lib/messages";
import {
  obligationPath,
  obligationsPath,
  occurrencePath,
} from "../../lib/queries/obligations";

export type CreateObligationRequest = ApiSchemas["CreateObligationRequest"];
export type UpdateObligationRequest = ApiSchemas["UpdateObligationRequest"];
export type ObligationResponse = ApiSchemas["Obligation"];

export async function createObligation(
  client: QueryClient,
  spaceId: string,
  body: CreateObligationRequest,
): Promise<ObligationResponse> {
  return personalWrite(
    client,
    spaceId,
    "create-obligation",
    body,
    async (key) =>
      unwrap(
        await apiClient.POST(obligationsPath, {
          params: {
            path: { spaceId },
            header: { "Idempotency-Key": key },
          },
          body,
        }),
      ),
  );
}

export async function updateObligation(
  spaceId: string,
  obligationId: string,
  body: UpdateObligationRequest,
): Promise<void> {
  await unwrap(
    await apiClient.PATCH(obligationPath, {
      params: { path: { spaceId, obligationId } },
      body,
    }),
  );
}

export async function archiveObligation(
  spaceId: string,
  obligationId: string,
): Promise<void> {
  await unwrap(
    await apiClient.DELETE(obligationPath, {
      params: { path: { spaceId, obligationId } },
    }),
  );
}

export async function adjustOccurrence(
  spaceId: string,
  occurrenceId: string,
  expectedAmount: string,
): Promise<void> {
  await unwrap(
    await apiClient.PATCH(occurrencePath, {
      params: { path: { spaceId, occurrenceId } },
      body: { expectedAmount },
    }),
  );
}

export async function payOccurrence(
  spaceId: string,
  occurrenceId: string,
  body: ApiSchemas["PayOccurrenceRequest"],
  key: string,
): Promise<void> {
  await unwrap(
    await apiClient.POST(
      "/api/v1/spaces/{spaceId}/obligation-occurrences/{occurrenceId}/pay",
      {
        params: {
          path: { spaceId, occurrenceId },
          header: { "Idempotency-Key": key },
        },
        body,
      },
    ),
  );
}

export async function payOccurrenceCard(
  spaceId: string,
  occurrenceId: string,
  body: ApiSchemas["CardPaymentRequest"],
  key: string,
): Promise<void> {
  await unwrap(
    await apiClient.POST(
      "/api/v1/spaces/{spaceId}/obligation-occurrences/{occurrenceId}/card-payment",
      {
        params: {
          path: { spaceId, occurrenceId },
          header: { "Idempotency-Key": key },
        },
        body,
      },
    ),
  );
}

export async function linkOccurrence(
  spaceId: string,
  occurrenceId: string,
  transactionId: string,
  key: string,
): Promise<void> {
  await unwrap(
    await apiClient.POST(
      "/api/v1/spaces/{spaceId}/obligation-occurrences/{occurrenceId}/link",
      {
        params: {
          path: { spaceId, occurrenceId },
          header: { "Idempotency-Key": key },
        },
        body: { transactionId },
      },
    ),
  );
}

export async function unlinkOccurrence(
  spaceId: string,
  occurrenceId: string,
): Promise<void> {
  await unwrap(
    await apiClient.DELETE(
      "/api/v1/spaces/{spaceId}/obligation-occurrences/{occurrenceId}/link",
      {
        params: { path: { spaceId, occurrenceId } },
      },
    ),
  );
}

export async function skipOccurrence(
  spaceId: string,
  occurrenceId: string,
): Promise<void> {
  await unwrap(
    await apiClient.POST(
      "/api/v1/spaces/{spaceId}/obligation-occurrences/{occurrenceId}/skip",
      {
        params: { path: { spaceId, occurrenceId } },
      },
    ),
  );
}

export async function unskipOccurrence(
  spaceId: string,
  occurrenceId: string,
): Promise<void> {
  await unwrap(
    await apiClient.DELETE(
      "/api/v1/spaces/{spaceId}/obligation-occurrences/{occurrenceId}/skip",
      {
        params: { path: { spaceId, occurrenceId } },
      },
    ),
  );
}

export async function dismissReminder(
  spaceId: string,
  occurrenceId: string,
): Promise<void> {
  await unwrap(
    await apiClient.POST(
      "/api/v1/spaces/{spaceId}/reminders/{occurrenceId}/dismiss",
      {
        params: { path: { spaceId, occurrenceId } },
      },
    ),
  );
}

export async function snoozeReminder(
  spaceId: string,
  occurrenceId: string,
  days: number,
): Promise<void> {
  await unwrap(
    await apiClient.POST(
      "/api/v1/spaces/{spaceId}/reminders/{occurrenceId}/snooze",
      {
        params: { path: { spaceId, occurrenceId } },
        body: { days },
      },
    ),
  );
}

export function invalidateObligationFinance(
  queryClient: QueryClient,
  spaceId: string,
) {
  return invalidateSpaceFinance(queryClient, spaceId);
}

export function obligationError(error: unknown): Message {
  if (!(error instanceof ApiError))
    return errorMessage(error, "paymentsActionError");
  if (error.status === 404) return "paymentsNotFound";
  switch (error.code) {
    case "IDEMPOTENCY_KEY_REUSED":
      return "paymentsKeyConflict";
    case "ALREADY_REVERSED":
      return "paymentsAlreadyReversed";
    case "OBLIGATION_STATE_CONFLICT":
      return "paymentsStateConflict";
    case "OBLIGATION_PAYMENT_TYPE_MISMATCH":
      return "paymentsTypeChanged";
    case "INSUFFICIENT_CASH":
      return "paymentsInsufficientCash";
  }
  if (error.status === 400) return "invalidInput";
  return errorMessage(error, "paymentsActionError");
}
