type ErrorEnvelope = {
  code: string;
  message: string;
  requestId?: string;
  details?: unknown;
};

export class ApiError extends Error {
  constructor(
    public readonly status: number,
    public readonly envelope?: ErrorEnvelope,
    public readonly retryAfterSeconds: number | null = null,
  ) {
    super(envelope?.message ?? String(status));
    this.name = "ApiError";
  }
}

function errorEnvelope(value: unknown): ErrorEnvelope | undefined {
  if (!value || typeof value !== "object" || !("error" in value)) return;
  const { error } = value;
  if (
    !error ||
    typeof error !== "object" ||
    !("code" in error) ||
    typeof error.code !== "string" ||
    !("message" in error) ||
    typeof error.message !== "string"
  )
    return;
  return {
    code: error.code,
    message: error.message,
    requestId:
      "requestId" in error && typeof error.requestId === "string"
        ? error.requestId
        : undefined,
    details: "details" in error ? error.details : undefined,
  };
}

async function request(path: string, options: RequestInit): Promise<Response> {
  const response = await fetch(`/api/v1${path}`, {
    ...options,
    credentials: "same-origin",
    redirect: "error",
    cache: "no-store",
  });
  if (!response.ok) {
    const body: unknown = await response.json().catch(() => undefined);
    const retryAfter = response.headers.get("Retry-After");
    const seconds =
      retryAfter !== null && /^\d+$/.test(retryAfter)
        ? Number(retryAfter)
        : null;
    throw new ApiError(response.status, errorEnvelope(body), seconds);
  }
  return response;
}

export async function postAuth(
  path: AuthPath,
  payload?: Record<string, string>,
): Promise<void> {
  await request(`/auth/${path}`, {
    method: "POST",
    ...(payload && {
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    }),
  });
}

type AuthPath =
  | "register"
  | "login"
  | "logout"
  | "email-verification/confirm"
  | "email-verification/request"
  | "email-verification/resend"
  | "password-reset/request"
  | "password-reset/confirm";

export type Profile = {
  email: string;
  displayName: string | null;
  preferredLocale: "es" | "en";
  timeZone: string;
  remindersEnabled: boolean;
  emailVerified: boolean;
};

export async function getProfile(signal: AbortSignal): Promise<Profile> {
  const response = await request("/me/profile", { method: "GET", signal });
  return response.json();
}

export async function updatePreferredLocale(
  preferredLocale: Profile["preferredLocale"],
): Promise<Profile> {
  const response = await request("/me/profile", {
    method: "PATCH",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ preferredLocale }),
  });
  return response.json();
}

export async function updateRemindersEnabled(
  remindersEnabled: boolean,
): Promise<Profile> {
  const response = await request("/me/profile", {
    method: "PATCH",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ remindersEnabled }),
  });
  return response.json();
}

export async function hasSession(signal: AbortSignal): Promise<boolean> {
  try {
    await request("/auth/session", { method: "GET", signal });
    return true;
  } catch (error) {
    if (error instanceof ApiError && error.status === 401) return false;
    throw error;
  }
}
