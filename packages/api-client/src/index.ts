import createClient from "openapi-fetch";

import type { components, paths } from "./schema";

export type ApiSchemas = components["schemas"];
export type ApiErrorCode = ApiSchemas["ErrorCode"];
export type ApiErrorEnvelope = ApiSchemas["ErrorEnvelope"];
export type ApiErrorDetails = ApiSchemas["ErrorDetails"];
export type ApiPaths = paths;

// Endpoints are relative to the same origin that serves the SPA and proxy
// (docs/02). Session cookies are first-party and sent with same-origin requests.
export const apiClient = createClient<paths>({
  credentials: "same-origin",
});

export class ApiError extends Error {
  readonly status: number;
  readonly code: ApiErrorCode | "UNEXPECTED_ERROR";
  readonly requestId: string;
  readonly details: ApiErrorDetails;
  readonly retryAfterSeconds: number | null;

  constructor(response: Response, envelope?: ApiErrorEnvelope) {
    super(envelope?.error.message ?? `HTTP ${response.status}`);
    this.name = "ApiError";
    this.status = response.status;
    this.code = envelope?.error.code ?? "UNEXPECTED_ERROR";
    this.requestId = envelope?.error.requestId ?? response.headers.get("X-Request-ID") ?? "";
    this.details = envelope?.error.details ?? {};
    const retryAfter = response.headers.get("Retry-After");
    this.retryAfterSeconds =
      retryAfter !== null && /^\d+$/.test(retryAfter) ? Number(retryAfter) : null;
  }
}

export function isApiErrorEnvelope(value: unknown): value is ApiErrorEnvelope {
  if (typeof value !== "object" || value === null || !("error" in value)) {
    return false;
  }
  const error = (value as { error: unknown }).error;
  return (
    typeof error === "object" &&
    error !== null &&
    typeof (error as { code?: unknown }).code === "string" &&
    typeof (error as { message?: unknown }).message === "string" &&
    typeof (error as { requestId?: unknown }).requestId === "string" &&
    typeof (error as { details?: unknown }).details === "object" &&
    (error as { details?: unknown }).details !== null
  );
}

export function toApiError(response: Response, body: unknown): ApiError {
  return new ApiError(response, isApiErrorEnvelope(body) ? body : undefined);
}

// Unwraps an openapi-fetch result into typed data or throws ApiError.
export async function unwrap<T>(result: {
  data?: T;
  error?: unknown;
  response: Response;
}): Promise<T> {
  if (!result.response.ok) {
    throw toApiError(result.response, result.error);
  }
  return result.data as T;
}
