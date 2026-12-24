import { setTestFetch } from "./features/movement-form/test-request";
import { createMemoryHistory } from "@tanstack/react-router";
import { renderRoute } from "./render-route.test-support";
import {
  act,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { beforeEach, expect, it, vi } from "vitest";
import { clearSessionCache } from "./lib/session-cache";
import { publicLocale, rememberPublicLocale } from "./lib/public-locale";
import { categoryKeys } from "./lib/queries/categories";
import { budgetKeys } from "./lib/queries/budgets";
import { transactionsKey } from "./lib/queries/transactions";
import { obligationKeys } from "./lib/queries/obligations";
import { profileKey, sessionIdentityQuery } from "./lib/profile";
import { makeRouter } from "./router";

const privateQueryKey = ["accounts"] as const;

const profile = {
  displayName: "Ada",
  email: "user@example.test",
  preferredLocale: "en",
  timeZone: "America/El_Salvador",
  emailVerified: true,
  remindersEnabled: true,
  householdEmails: true,
  marketingEmails: false,
  avatarIcon: null,
  avatarColor: null,
  weekStart: "MONDAY",
  hideAmountsByDefault: false,
};

function openAccountMenu() {
  const trigger = screen.getByRole("button", {
    name: /Account menu|Menú de cuenta/,
  });
  fireEvent.click(trigger);
  return trigger;
}

beforeEach(() => {
  setTestFetch(async (input) => {
    expect(new URL((input as Request).url).pathname).toBe(
      "/api/v1/auth/registration",
    );
    return Response.json({
      invitationRequired: false,
      supportEmail: "help@example.test",
    });
  });
});

async function show(
  path: string,
  fetch: ReturnType<typeof vi.fn>,
  token?: string,
) {
  vi.stubGlobal("fetch", fetch);
  const router = makeRouter(
    publicLocale(new URL(path, "http://localhost").search),
    createMemoryHistory({ initialEntries: [path] }),
    token ? { path, token } : undefined,
  );
  await renderRoute(router);
  return router;
}

it("redirects to login on a protected route when the profile returns 401", async () => {
  const fetch = vi.fn().mockResolvedValue(
    Response.json(
      {
        error: { code: "UNAUTHENTICATED", message: "Sesión no válida." },
      },
      { status: 401 },
    ),
  );
  const router = await show("/app", fetch);
  expect(
    await screen.findByRole("heading", { name: "Iniciar sesión" }),
  ).toBeVisible();
  expect(router.state.location.pathname).toBe("/login");
  expect(fetch).toHaveBeenCalledWith(
    "/api/v1/me/profile",
    expect.objectContaining({ credentials: "same-origin" }),
  );
});

it("clears private data when a navigation revalidates a different profile", async () => {
  const fetch = vi
    .fn()
    .mockImplementation(() => Promise.resolve(Response.json(profile)));
  const router = await show("/app", fetch);
  await screen.findByRole("heading", { name: "Hello, Ada" });
  const client = router.options.context.queryClient;
  client.setQueryData(privateQueryKey, ["private"]);
  sessionStorage.setItem("amuniva:hide-amounts", "previous:false");
  fetch.mockImplementation(() =>
    Promise.resolve(Response.json({ ...profile, email: "other@example.test" })),
  );
  // The outgoing route can render once more between cache removal and unmount.
  const cache = client.getQueryCache();
  const previous = cache.find({ queryKey: profileKey });
  expect(previous?.state.data).toEqual(profile);
  let removed = false;
  let restored = false;
  const unsubscribe = cache.subscribe(({ type, query }) => {
    if (type === "removed" && query === previous) removed = true;
    if (removed && client.getQueryData(profileKey) !== undefined)
      restored = true;
  });
  await act(() => router.navigate({ to: "/app/accounts" }));
  await screen.findByRole("heading", { name: "Iniciar sesión" });
  unsubscribe();
  expect(removed).toBe(true);
  expect(restored).toBe(false);
  expect(router.state.location.pathname).toBe("/login");
  expect(client.getQueryData(privateQueryKey)).toBeUndefined();
  expect(client.getQueryData(profileKey)).toBeUndefined();
  expect(sessionStorage.getItem("amuniva:hide-amounts")).toBeNull();
});

it("keeps a service error on the protected route and retries", async () => {
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(
      Response.json(
        { error: { code: "AUTH_UNAVAILABLE", message: "Error" } },
        { status: 503 },
      ),
    )
    .mockResolvedValueOnce(Response.json(profile));
  const router = await show("/app", fetch);
  fireEvent.click(await screen.findByRole("button", { name: "Reintentar" }));
  expect(
    await screen.findByRole("heading", { name: "Hello, Ada" }),
  ).toBeVisible();
  expect(router.state.location.pathname).toBe("/app");
});

it("moves focus to the auth heading on navigation", async () => {
  const fetch = vi.fn();
  await show("/login", fetch);
  const heading = await screen.findByRole("heading", {
    name: "Iniciar sesión",
  });
  await waitFor(() => expect(heading).toHaveFocus());
});

it.each([
  "/login",
  "/register",
  "/forgot-password",
  "/reset-password",
  "/verify-email",
  "/household-invitations",
])("provides a single footer language control on %s", async (path) => {
  await show(
    path,
    vi.fn(async () => Response.json({ ...profile, preferredLocale: "es" })),
  );
  const footer = await screen.findByRole("contentinfo");
  expect(footer).toContainElement(
    screen.getByRole("radiogroup", { name: "Idioma" }),
  );
  fireEvent.click(within(footer).getByRole("radio", { name: "English" }));
  expect(publicLocale("")).toBe("en");
  expect(
    within(footer).getByRole("radiogroup", { name: "Language" }),
  ).toBeVisible();
});

it("uses an active household recipient’s profile language over the link", async () => {
  await show(
    "/household-invitations?lang=es",
    vi.fn(async () => Response.json(profile)),
  );
  expect(
    await screen.findByRole("radiogroup", { name: "Language" }),
  ).toBeVisible();
  expect(document.documentElement.lang).toBe("en");
});

it("applies the profile locale even after a guest language choice", async () => {
  const fetch = vi.fn().mockResolvedValue(
    Response.json({
      ...profile,
      preferredLocale: "es",
    }),
  );
  const router = await show("/login", fetch);
  expect(
    await screen.findByRole("radiogroup", { name: "Idioma" }),
  ).toBeVisible();
  fireEvent.click(screen.getByRole("radio", { name: "English" }));
  expect(screen.getByRole("heading", { name: "Sign in" })).toBeVisible();
  expect(screen.getByRole("radio", { name: "English" })).toBeChecked();
  expect(publicLocale("")).toBe("en");
  expect(fetch).not.toHaveBeenCalled();
  await act(() => router.navigate({ to: "/app" }));
  expect(
    await screen.findByRole("heading", { name: "Hola, Ada" }),
  ).toBeVisible();
  expect(document.documentElement).toHaveAttribute("lang", "es");
});

it("keeps an English account independent of remembered Spanish", async () => {
  rememberPublicLocale("es");
  await show(
    "/app",
    vi.fn(async () => Response.json(profile)),
  );
  await screen.findByRole("heading", { name: "Hello, Ada" });
  expect(document.documentElement.lang).toBe("en");
  expect(publicLocale("")).toBe("es");
});

it.each(["fr-FR", null])(
  "falls back to Spanish for a profile locale of %s",
  async (preferredLocale) => {
    const fetch = vi
      .fn()
      .mockResolvedValue(Response.json({ ...profile, preferredLocale }));
    await show("/app", fetch);
    expect(
      await screen.findByRole("heading", { name: "Hola, Ada" }),
    ).toBeVisible();
    expect(screen.getByRole("radio", { name: "Español" })).toBeChecked();
    expect(screen.getByRole("radiogroup", { name: "Idioma" })).toBeVisible();
    expect(document.documentElement).toHaveAttribute("lang", "es");
  },
);

it("updates the language optimistically and saves it to the profile query", async () => {
  let complete: (response: Response) => void = () => {};
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(Response.json(profile))
    .mockImplementationOnce(
      () =>
        new Promise<Response>((resolve) => {
          complete = resolve;
        }),
    );
  const router = await show("/app", fetch);
  await screen.findByRole("heading", { name: "Hello, Ada" });
  const client = router.options.context.queryClient;
  const key = categoryKeys.list("personal", "INCOME");
  client.setQueryData(key, ["Salary"]);
  const selector = within(screen.getByRole("contentinfo")).getByRole("radio", {
    name: "Español",
  });
  fireEvent.click(selector);
  await waitFor(() => expect(selector).toBeDisabled());
  expect(screen.getByRole("heading", { name: "Hola, Ada" })).toBeVisible();
  expect(document.documentElement).toHaveAttribute("lang", "es");
  expect(fetch).toHaveBeenNthCalledWith(
    2,
    "/api/v1/me/profile",
    expect.objectContaining({
      method: "PATCH",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json" },
      body: '{"preferredLocale":"es"}',
    }),
  );
  expect(client.getQueryData(key)).toEqual(["Salary"]);
  await act(async () =>
    complete(Response.json({ ...profile, preferredLocale: "es" })),
  );
  await waitFor(() => expect(selector).toBeEnabled());
  expect(client.getQueryData(key)).toBeUndefined();
  expect(screen.getByRole("radio", { name: "Español" })).toBeChecked();
  expect(screen.getByRole("radiogroup", { name: "Idioma" })).toBeVisible();
  expect(router.options.context.queryClient.getQueryData(profileKey)).toEqual({
    ...profile,
    preferredLocale: "es",
  });
});

it("rolls the language back and announces a polite error if the profile update fails", async () => {
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(Response.json(profile))
    .mockResolvedValueOnce(new Response(null, { status: 503 }));
  const router = await show("/app", fetch);
  await screen.findByRole("heading", { name: "Hello, Ada" });
  fireEvent.click(screen.getByRole("radio", { name: "Español" }));
  const feedback = await screen.findByText(
    "We couldn’t save your language. Try again.",
  );
  expect(feedback.closest('[role="status"]')).toBeVisible();
  expect(screen.getByRole("contentinfo")).toContainElement(feedback);
  expect(screen.getByRole("radio", { name: "Español" })).not.toBeChecked();
  expect(screen.getByRole("radio", { name: "English" })).toBeChecked();
  expect(screen.getByRole("radiogroup", { name: "Language" })).toBeVisible();
  expect(document.documentElement).toHaveAttribute("lang", "en");
  expect(router.options.context.queryClient.getQueryData(profileKey)).toEqual(
    profile,
  );
});

it("lets the global mutation handler clear the session after a profile PATCH returns 401", async () => {
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(Response.json(profile))
    .mockResolvedValueOnce(new Response(null, { status: 401 }));
  const router = await show("/app", fetch);
  const { queryClient } = router.options.context;
  queryClient.setQueryData(privateQueryKey, ["signed-in user"]);
  await screen.findByRole("heading", { name: "Hello, Ada" });
  fireEvent.click(screen.getByRole("radio", { name: "Español" }));
  expect(
    await screen.findByRole("heading", { name: "Iniciar sesión" }),
  ).toBeVisible();
  expect(router.state.location.pathname).toBe("/login");
  await waitFor(() => {
    expect(queryClient.getQueryData(profileKey)).toBeUndefined();
    expect(queryClient.getQueryData(privateQueryKey)).toBeUndefined();
  });
  expect(screen.queryByText(/guardar el idioma/)).not.toBeInTheDocument();
});

it("caps an oversized login Retry-After at 900 seconds", async () => {
  const fetch = vi
    .fn()
    .mockResolvedValue(
      Response.json(
        { error: { code: "RATE_LIMITED", message: "Limited" } },
        { status: 429, headers: { "Retry-After": "1000000000" } },
      ),
    );
  await show("/login", fetch);
  fireEvent.change(await screen.findByLabelText("Correo electrónico"), {
    target: { value: "user@example.test" },
  });
  fireEvent.change(screen.getByLabelText("Contraseña"), {
    target: { value: "valid password" },
  });
  const submit = screen.getByRole("button", { name: "Iniciar sesión" });
  submit.focus();
  vi.useFakeTimers();
  try {
    await act(async () => {
      fireEvent.click(submit);
      await vi.advanceTimersByTimeAsync(10);
    });
    expect(submit).toBeDisabled();
    fireEvent.submit(submit.closest("form")!);
    expect(fetch).toHaveBeenCalledTimes(1);
    const status = screen.getByRole("group", {
      name: "Demasiados intentos. Inténtalo de nuevo en 900 s.",
    });
    expect(status).toHaveFocus();
    await act(() => vi.advanceTimersByTimeAsync(899000));
    expect(submit).toBeDisabled();
    await act(() => vi.advanceTimersByTimeAsync(1000));
    expect(submit).toBeEnabled();
    expect(status).toHaveAccessibleName("Ya puedes reintentar.");
    expect(status).toHaveFocus();
  } finally {
    vi.useRealTimers();
  }
});

it.each(["broadcast", "storage"])(
  "publishes a session signal after login using %s",
  async (transport) => {
    const postMessage = vi.fn();
    class Channel {
      postMessage = postMessage;
      close() {}
    }
    vi.stubGlobal(
      "BroadcastChannel",
      transport === "broadcast" ? Channel : undefined,
    );
    const storage = vi.spyOn(Storage.prototype, "setItem");
    try {
      const fetch = vi.fn((path: string) => {
        if (path === "/api/v1/auth/login")
          return Promise.resolve(new Response(null, { status: 204 }));
        if (path === "/api/v1/me/profile")
          return Promise.resolve(Response.json(profile));
        return Promise.resolve(new Response(null, { status: 404 }));
      });
      await show("/login", fetch);
      fireEvent.change(await screen.findByLabelText("Correo electrónico"), {
        target: { value: "user@example.test" },
      });
      fireEvent.change(screen.getByLabelText("Contraseña"), {
        target: { value: "valid password" },
      });
      fireEvent.click(screen.getByRole("button", { name: "Iniciar sesión" }));
      await screen.findByRole("heading", { name: "Hello, Ada" });
      if (transport === "broadcast")
        expect(postMessage).toHaveBeenCalledExactlyOnceWith({ spaceId: null });
      else
        expect(storage).toHaveBeenCalledWith(
          "amuniva:revocation",
          JSON.stringify({ spaceId: null }),
        );
    } finally {
      storage.mockRestore();
      vi.unstubAllGlobals();
    }
  },
);

it("logs in with the documented request, then loads and clears the profile on logout", async () => {
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(new Response(null, { status: 204 }))
    .mockResolvedValueOnce(Response.json(profile))
    .mockResolvedValueOnce(new Response(null, { status: 204 }))
    .mockResolvedValueOnce(new Response(null, { status: 401 }));
  const router = await show("/login", fetch);
  const { queryClient } = router.options.context;
  queryClient.setQueryData(privateQueryKey, ["previous user"]);
  fireEvent.change(await screen.findByLabelText("Correo electrónico"), {
    target: { value: "user@example.test" },
  });
  fireEvent.change(screen.getByLabelText("Contraseña"), {
    target: { value: "valid password" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Iniciar sesión" }));
  await screen.findByRole("heading", { name: "Hello, Ada" });
  expect(
    within(screen.getByRole("main")).getByText(profile.email),
  ).toBeVisible();
  expect(queryClient.getQueryData(privateQueryKey)).toBeUndefined();
  queryClient.setQueryData(privateQueryKey, ["signed-in user"]);
  expect(fetch).toHaveBeenNthCalledWith(
    1,
    "/api/v1/auth/login",
    expect.objectContaining({
      method: "POST",
      body: '{"email":"user@example.test","password":"valid password"}',
    }),
  );
  openAccountMenu();
  fireEvent.click(screen.getByRole("menuitem", { name: "Sign out" }));
  expect(
    await screen.findByRole("heading", { name: "Iniciar sesión" }),
  ).toBeVisible();
  expect(fetch).toHaveBeenNthCalledWith(
    3,
    "/api/v1/auth/logout",
    expect.objectContaining({ method: "POST" }),
  );
  expect(screen.queryByText("user@example.test")).not.toBeInTheDocument();
  await waitFor(() =>
    expect(queryClient.getQueryData(privateQueryKey)).toBeUndefined(),
  );
  await router.navigate({ to: "/app" });
  await waitFor(() => expect(router.state.location.pathname).toBe("/login"));
});

it("posts reset with the fragment token and the newPassword field", async () => {
  const fetch = vi.fn().mockResolvedValue(new Response(null, { status: 204 }));
  const postMessage = vi.fn();
  vi.stubGlobal(
    "BroadcastChannel",
    class {
      postMessage = postMessage;
      close() {}
    },
  );
  const router = await show("/reset-password", fetch, "test-token");
  const { queryClient } = router.options.context;
  queryClient.setQueryData(privateQueryKey, ["previous user"]);
  fireEvent.change(await screen.findByLabelText("Nueva contraseña"), {
    target: { value: "new password test" },
  });
  fireEvent.change(screen.getByLabelText("Confirmar contraseña"), {
    target: { value: "new password test" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Cambiar contraseña" }));
  expect(await screen.findByText(/Tu contraseña se actualizó/)).toBeVisible();
  expect(postMessage).toHaveBeenCalledExactlyOnceWith({ spaceId: null });
  expect(queryClient.getQueryData(privateQueryKey)).toBeUndefined();
  expect(fetch).toHaveBeenCalledWith(
    "/api/v1/auth/password-reset/confirm",
    expect.objectContaining({
      body: '{"newPassword":"new password test","token":"test-token"}',
    }),
  );
});

it("asks for the email on /verify-email without a token and uses the public endpoint", async () => {
  const fetch = vi.fn().mockResolvedValue(new Response(null, { status: 202 }));
  const router = await show("/verify-email", fetch);
  expect(
    await screen.findByRole("heading", {
      name: "Reenviar correo de verificación",
    }),
  ).toBeVisible();
  expect(screen.queryByText(/enlace es inválido/)).not.toBeInTheDocument();
  expect(fetch).not.toHaveBeenCalled();
  fireEvent.change(screen.getByLabelText("Correo electrónico"), {
    target: { value: "user@example.test" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Reenviar correo" }));
  expect(
    await screen.findByText(
      "Si la cuenta existe y aún no está verificada, te enviaremos un nuevo enlace.",
    ),
  ).toBeVisible();
  expect(fetch).toHaveBeenCalledWith(
    "/api/v1/auth/email-verification/request",
    expect.objectContaining({
      method: "POST",
      body: '{"email":"user@example.test"}',
    }),
  );
  expect(router.state.location.pathname).toBe("/verify-email");
  expect(JSON.stringify(router.state.location)).not.toContain(
    "user@example.test",
  );
  expect(localStorage.length).toBe(0);
  expect(sessionStorage.length).toBe(0);
});

it("omits the verification resend action from login", async () => {
  await show("/login", vi.fn());
  await screen.findByRole("heading", { name: "Iniciar sesión" });
  expect(
    screen.queryByRole("link", { name: "Reenviar correo de verificación" }),
  ).not.toBeInTheDocument();
  expect(
    screen.queryByRole("button", { name: "Reenviar correo de verificación" }),
  ).not.toBeInTheDocument();
});

it.each([
  {
    path: "/register",
    endpoint: "register",
    title: "Crear cuenta",
    confirmation: /Si el registro/,
    password: "new password test",
  },
  {
    path: "/forgot-password",
    endpoint: "password-reset/request",
    title: "Enviar enlace",
    confirmation: /Si el correo está asociado/,
  },
])(
  "submits $path and displays the generic success message",
  async ({ path, endpoint, title, confirmation, password }) => {
    const fetch = vi
      .fn()
      .mockResolvedValue(new Response(null, { status: 202 }));
    await show(path, fetch);
    fireEvent.change(await screen.findByLabelText("Correo electrónico"), {
      target: { value: "user@example.test" },
    });
    if (password) {
      fireEvent.click(await screen.findByRole("checkbox"));
      fireEvent.change(screen.getByLabelText("Contraseña"), {
        target: { value: password },
      });
      fireEvent.change(screen.getByLabelText("Confirmar contraseña"), {
        target: { value: password },
      });
    }
    fireEvent.click(screen.getByRole("button", { name: title }));
    expect(await screen.findByText(confirmation)).toBeVisible();
    expect(fetch).toHaveBeenCalledWith(
      `/api/v1/auth/${endpoint}`,
      expect.objectContaining({
        method: "POST",
        body: JSON.stringify({
          email: "user@example.test",
          password,
          acceptedLegalVersion: password ? "2026-12-24" : undefined,
          locale: password ? "es" : undefined,
        }),
      }),
    );
  },
);

it("submits the verification token and confirms success", async () => {
  const fetch = vi.fn().mockResolvedValue(new Response(null, { status: 204 }));
  await show("/verify-email", fetch, "test-token");
  fireEvent.click(
    await screen.findByRole("button", { name: "Verificar correo" }),
  );
  expect(
    await screen.findByText("Tu correo se verificó correctamente."),
  ).toBeVisible();
  expect(fetch).toHaveBeenCalledWith(
    "/api/v1/auth/email-verification/confirm",
    expect.objectContaining({
      method: "POST",
      body: '{"token":"test-token"}',
    }),
  );
});

it("blocks invalid form input and focuses the first field with an error", async () => {
  const fetch = vi.fn();
  await show("/register", fetch);
  fireEvent.click(await screen.findByRole("button", { name: "Crear cuenta" }));
  const email = screen.getByLabelText("Correo electrónico");
  expect(email).toHaveFocus();
  expect(email).toHaveAccessibleDescription("Completa este campo.");
  expect(fetch).not.toHaveBeenCalled();
});

it("allows a Unicode email local part supported by the API", async () => {
  const fetch = vi.fn().mockResolvedValue(new Response(null, { status: 202 }));
  await show("/forgot-password", fetch);
  fireEvent.change(await screen.findByLabelText("Correo electrónico"), {
    target: { value: "é@example.test" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Enviar enlace" }));
  expect(await screen.findByText(/Si el correo está asociado/)).toBeVisible();
  expect(fetch).toHaveBeenCalledWith(
    "/api/v1/auth/password-reset/request",
    expect.objectContaining({
      body: '{"email":"é@example.test"}',
    }),
  );
});

function invalidToken() {
  return Response.json(
    { error: { code: "INVALID_TOKEN", message: "Token no válido." } },
    { status: 400 },
  );
}

it("discards an invalid reset token and offers a new recovery link", async () => {
  const fetch = vi.fn().mockResolvedValue(invalidToken());
  const router = await show("/reset-password", fetch, "expired");
  fireEvent.change(await screen.findByLabelText("Nueva contraseña"), {
    target: { value: "new password test" },
  });
  fireEvent.change(screen.getByLabelText("Confirmar contraseña"), {
    target: { value: "new password test" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Cambiar contraseña" }));
  expect(
    await screen.findByRole("link", { name: "Enviar enlace" }),
  ).toHaveAttribute("href", "/forgot-password");
  expect(router.options.context.getToken()).toBeUndefined();
  expect(
    screen.queryByRole("button", { name: "Cambiar contraseña" }),
  ).not.toBeInTheDocument();
});

it("offers verification resend after an invalid token when the session is valid", async () => {
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(invalidToken())
    .mockResolvedValueOnce(
      Response.json({ userId: "test", expiresAt: "2026-12-18T00:00:00Z" }),
    )
    .mockResolvedValueOnce(new Response(null, { status: 202 }));
  const router = await show("/verify-email", fetch, "expired");
  fireEvent.click(
    await screen.findByRole("button", { name: "Verificar correo" }),
  );
  fireEvent.click(
    await screen.findByRole("button", {
      name: "Reenviar enlace de verificación",
    }),
  );
  expect(await screen.findByText(/recibirás un enlace nuevo/)).toBeVisible();
  expect(router.options.context.getToken()).toBeUndefined();
  expect(fetch).toHaveBeenNthCalledWith(
    2,
    "/api/v1/auth/session",
    expect.objectContaining({ method: "GET" }),
  );
  expect(fetch).toHaveBeenNthCalledWith(
    3,
    "/api/v1/auth/email-verification/resend",
    expect.objectContaining({ method: "POST", body: "{}" }),
  );
});

it("uses the public endpoint for an invalid verification token without a session", async () => {
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(invalidToken())
    .mockResolvedValueOnce(new Response(null, { status: 401 }))
    .mockResolvedValueOnce(new Response(null, { status: 202 }));
  await show("/verify-email", fetch, "expired");
  fireEvent.click(
    await screen.findByRole("button", { name: "Verificar correo" }),
  );
  await waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
  expect(
    screen.getByRole("link", { name: "Volver a iniciar sesión" }),
  ).toBeVisible();
  expect(
    screen.queryByRole("button", { name: "Reenviar enlace de verificación" }),
  ).not.toBeInTheDocument();
  fireEvent.change(await screen.findByLabelText("Correo electrónico"), {
    target: { value: "user@example.test" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Reenviar correo" }));
  expect(
    await screen.findByText(
      "Si la cuenta existe y aún no está verificada, te enviaremos un nuevo enlace.",
    ),
  ).toBeVisible();
  expect(fetch).toHaveBeenNthCalledWith(
    3,
    "/api/v1/auth/email-verification/request",
    expect.objectContaining({
      method: "POST",
      body: '{"email":"user@example.test"}',
    }),
  );
});

it("shows the registered email and enforces the resend countdown with fake timers", async () => {
  const fetch = vi.fn().mockResolvedValue(new Response(null, { status: 202 }));
  const router = await show("/register", fetch);
  fireEvent.change(await screen.findByLabelText("Correo electrónico"), {
    target: { value: "user@example.test" },
  });
  fireEvent.change(screen.getByLabelText("Contraseña"), {
    target: { value: "valid password" },
  });
  fireEvent.change(screen.getByLabelText("Confirmar contraseña"), {
    target: { value: "valid password" },
  });
  fireEvent.click(await screen.findByRole("checkbox"));
  vi.useFakeTimers();
  try {
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "Crear cuenta" }));
      await vi.advanceTimersByTimeAsync(10);
    });
    expect(
      screen.getByText(
        "Si el registro está disponible para user@example.test, recibirás un enlace de verificación.",
      ),
    ).toBeVisible();
    const resend = screen.getByRole("button", { name: "Reenviar correo" });
    expect(resend).toBeDisabled();
    const countdown = screen.getByText("Podrás reenviar en 60 s.");
    expect(countdown).toBeVisible();
    expect(countdown).toHaveAttribute("aria-hidden", "true");
    const announcement = screen.getByText("Podrás reenviar el correo en 60 s.");
    expect(announcement).toHaveAttribute("aria-live", "polite");
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(JSON.stringify(router.state.location)).not.toContain(
      "user@example.test",
    );
    expect(localStorage.length).toBe(0);
    expect(sessionStorage.length).toBe(0);

    await act(async () => {
      await vi.advanceTimersByTimeAsync(30_000);
    });
    expect(screen.getByText("Podrás reenviar en 30 s.")).toBeVisible();
    expect(resend).toBeDisabled();
    // The live region does not re-announce every second.
    expect(
      screen.getByText("Podrás reenviar el correo en 60 s."),
    ).toBeInTheDocument();

    await act(async () => {
      await vi.advanceTimersByTimeAsync(30_000);
    });
    expect(resend).toBeEnabled();
    expect(screen.getByText("Ya puedes reenviar el correo.")).toHaveAttribute(
      "aria-live",
      "polite",
    );
    expect(screen.queryByText(/Podrás reenviar en/)).not.toBeInTheDocument();

    await act(async () => {
      fireEvent.click(resend);
      await vi.advanceTimersByTimeAsync(10);
    });
    expect(
      screen.getByText(
        "Si la cuenta existe y aún no está verificada, te enviaremos un nuevo enlace.",
      ),
    ).toBeVisible();
    expect(fetch).toHaveBeenNthCalledWith(
      2,
      "/api/v1/auth/email-verification/request",
      expect.objectContaining({
        method: "POST",
        body: '{"email":"user@example.test"}',
      }),
    );
    expect(resend).toBeDisabled();
    expect(screen.getByText("Podrás reenviar en 60 s.")).toBeVisible();
  } finally {
    vi.useRealTimers();
  }
});

it("respects Retry-After when the post-registration resend is rate limited", async () => {
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(new Response(null, { status: 202 }))
    .mockResolvedValueOnce(
      Response.json(
        { error: { code: "RATE_LIMITED", message: "Limited" } },
        { status: 429, headers: { "Retry-After": "120" } },
      ),
    );
  await show("/register", fetch);
  fireEvent.change(await screen.findByLabelText("Correo electrónico"), {
    target: { value: "user@example.test" },
  });
  fireEvent.change(screen.getByLabelText("Contraseña"), {
    target: { value: "valid password" },
  });
  fireEvent.change(screen.getByLabelText("Confirmar contraseña"), {
    target: { value: "valid password" },
  });
  fireEvent.click(await screen.findByRole("checkbox"));
  vi.useFakeTimers();
  try {
    await act(async () => {
      fireEvent.click(screen.getByRole("button", { name: "Crear cuenta" }));
      await vi.advanceTimersByTimeAsync(10);
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(60_000);
    });
    const resend = screen.getByRole("button", { name: "Reenviar correo" });
    expect(resend).toBeEnabled();
    await act(async () => {
      fireEvent.click(resend);
      await vi.advanceTimersByTimeAsync(10);
    });
    expect(resend).toBeDisabled();
    expect(
      screen.getByRole("group", {
        name: "Demasiados intentos. Inténtalo de nuevo en 120 s.",
      }),
    ).toBeVisible();
    expect(fetch).toHaveBeenCalledTimes(2);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(119_000);
    });
    expect(resend).toBeDisabled();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1_000);
    });
    expect(resend).toBeEnabled();
  } finally {
    vi.useRealTimers();
  }
});

it("shows friendly password guidance without byte jargon in both languages", async () => {
  const fetch = vi.fn();
  await show("/register", fetch);
  const password = await screen.findByLabelText("Contraseña");
  expect(password).toHaveAccessibleDescription(
    "Usa al menos 12 caracteres. Una frase fácil de recordar funciona bien.",
  );
  expect(screen.queryByText(/byte/i)).not.toBeInTheDocument();
  expect(
    screen.getAllByRole("button", { name: "Mostrar contraseña" }),
  ).toHaveLength(2);
  fireEvent.click(screen.getByRole("radio", { name: "English" }));
  expect(screen.getByLabelText("Password")).toHaveAccessibleDescription(
    "Use at least 12 characters. An easy-to-remember phrase works well.",
  );
  expect(screen.queryByText(/byte/i)).not.toBeInTheDocument();
});

it("blocks a mismatched confirmation and omits it from the request payload", async () => {
  const fetch = vi.fn().mockResolvedValue(new Response(null, { status: 202 }));
  await show("/register", fetch);
  fireEvent.change(await screen.findByLabelText("Correo electrónico"), {
    target: { value: "user@example.test" },
  });
  fireEvent.change(screen.getByLabelText("Contraseña"), {
    target: { value: "valid password" },
  });
  fireEvent.change(screen.getByLabelText("Confirmar contraseña"), {
    target: { value: "different password" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Crear cuenta" }));
  expect(fetch).not.toHaveBeenCalled();
  const confirm = screen.getByLabelText("Confirmar contraseña");
  expect(confirm).toHaveFocus();
  expect(confirm).toHaveAttribute("aria-invalid", "true");
  expect(confirm).toHaveAccessibleDescription("Las contraseñas no coinciden.");
  expect(confirm.getAttribute("aria-describedby")).toContain(
    `${confirm.id}-error`,
  );
  expect(document.getElementById(`${confirm.id}-error`)).toHaveTextContent(
    "Las contraseñas no coinciden.",
  );
  fireEvent.change(confirm, { target: { value: "valid password" } });
  const checkbox = await screen.findByRole("checkbox", {
    name: "Acepto los Términos y la Política de privacidad",
  });
  expect(checkbox).not.toBeChecked();
  fireEvent.click(screen.getByRole("button", { name: "Crear cuenta" }));
  expect(checkbox).toHaveFocus();
  expect(fetch).not.toHaveBeenCalled();
  fireEvent.click(checkbox);
  fireEvent.click(screen.getByRole("button", { name: "Crear cuenta" }));
  expect(await screen.findByText(/Si el registro/)).toBeVisible();
  expect(fetch).toHaveBeenCalledWith(
    "/api/v1/auth/register",
    expect.objectContaining({
      method: "POST",
      body: '{"email":"user@example.test","password":"valid password","acceptedLegalVersion":"2026-12-24","locale":"es"}',
    }),
  );
});

it("toggles password visibility without submitting and hides it on submit", async () => {
  const fetch = vi.fn();
  await show("/login", fetch);
  const password = await screen.findByLabelText("Contraseña");
  expect(password).toHaveAttribute("type", "password");
  const toggle = screen.getByRole("button", { name: "Mostrar contraseña" });
  expect(toggle).toHaveAttribute("type", "button");
  fireEvent.click(toggle);
  expect(password).toHaveAttribute("type", "text");
  const hide = screen.getByRole("button", { name: "Ocultar contraseña" });
  expect(hide).toHaveAttribute("aria-controls", password.id);
  expect(fetch).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "Iniciar sesión" }));
  expect(fetch).not.toHaveBeenCalled();
  expect(password).toHaveAttribute("type", "password");
  expect(
    screen.getByRole("button", { name: "Mostrar contraseña" }),
  ).toBeVisible();
  expect(screen.getByLabelText("Correo electrónico")).toHaveFocus();
});

it("rejects a multibyte password over the limit and accepts the boundary", async () => {
  const fetch = vi.fn().mockResolvedValue(new Response(null, { status: 202 }));
  await show("/register", fetch);
  fireEvent.change(await screen.findByLabelText("Correo electrónico"), {
    target: { value: "user@example.test" },
  });
  const tooLong = "🔒".repeat(129);
  fireEvent.change(screen.getByLabelText("Contraseña"), {
    target: { value: tooLong },
  });
  fireEvent.change(screen.getByLabelText("Confirmar contraseña"), {
    target: { value: tooLong },
  });
  fireEvent.click(screen.getByRole("button", { name: "Crear cuenta" }));
  expect(fetch).not.toHaveBeenCalled();
  const password = screen.getByLabelText("Contraseña");
  expect(password).toHaveFocus();
  expect(password).toHaveAccessibleDescription(
    "Usa al menos 12 caracteres. Una frase fácil de recordar funciona bien. La contraseña es demasiado larga.",
  );
  fireEvent.click(await screen.findByRole("checkbox"));
  const boundary = "🔒".repeat(128);
  fireEvent.change(password, { target: { value: boundary } });
  fireEvent.change(screen.getByLabelText("Confirmar contraseña"), {
    target: { value: boundary },
  });
  fireEvent.click(screen.getByRole("button", { name: "Crear cuenta" }));
  expect(await screen.findByText(/Si el registro/)).toBeVisible();
  expect(fetch).toHaveBeenCalledWith(
    "/api/v1/auth/register",
    expect.objectContaining({
      method: "POST",
      body: JSON.stringify({
        email: "user@example.test",
        password: boundary,
        acceptedLegalVersion: "2026-12-24",
        locale: "es",
      }),
    }),
  );
});

it("shows a friendly error when the password is too short", async () => {
  const fetch = vi.fn();
  await show("/register", fetch);
  fireEvent.change(await screen.findByLabelText("Correo electrónico"), {
    target: { value: "user@example.test" },
  });
  fireEvent.change(screen.getByLabelText("Contraseña"), {
    target: { value: "short" },
  });
  fireEvent.change(screen.getByLabelText("Confirmar contraseña"), {
    target: { value: "short" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Crear cuenta" }));
  expect(fetch).not.toHaveBeenCalled();
  expect(screen.getByLabelText("Contraseña")).toHaveFocus();
  expect(screen.getByLabelText("Contraseña")).toHaveAccessibleDescription(
    "Usa al menos 12 caracteres. Una frase fácil de recordar funciona bien. La contraseña es demasiado corta.",
  );
});

it.each([
  { avatarIcon: "owl", avatarColor: "plum" },
  { avatarIcon: null, avatarColor: null },
])("renders the profile card avatar for $avatarIcon", async (choice) => {
  const fetch = vi.fn(async () => Response.json({ ...profile, ...choice }));
  await show("/app", fetch);

  const heading = await screen.findByRole("heading", { name: "Your profile" });
  const avatar = heading.querySelector(".ui-avatar");
  expect(avatar).toHaveAttribute(
    "data-avatar-color",
    choice.avatarColor ?? "green",
  );
  if (choice.avatarIcon) {
    const headerAvatar = screen
      .getByLabelText(/Account menu/)
      .querySelector(".ui-avatar path");
    expect(headerAvatar).toBeInTheDocument();
    expect(avatar?.querySelector("path")).toHaveAttribute(
      "d",
      headerAvatar?.getAttribute("d"),
    );
  } else {
    expect(avatar).toHaveTextContent("A");
  }
});

it("opens the avatar menu, closes it with Escape and links to profile settings", async () => {
  const fetch = vi
    .fn()
    .mockImplementation(() => Promise.resolve(Response.json(profile)));
  await show("/app", fetch);
  await screen.findByRole("heading", { name: "Hello, Ada" });
  const trigger = openAccountMenu();
  expect(trigger).toHaveAccessibleName("Account menu Ada user@example.test");
  const menu = screen.getByRole("menu", { name: "Account menu" });
  expect(trigger).toHaveAttribute("aria-expanded", "true");
  expect(trigger).toHaveAttribute("aria-controls", menu.id);
  expect(trigger.closest("header")).toContainElement(menu);
  expect(document.querySelector("aside")).not.toContainElement(trigger);
  expect(
    document.querySelectorAll('a[href="/app/settings/profile"]'),
  ).toHaveLength(1);
  const identity = document.querySelector(".account-menu__identity");
  expect(identity).toHaveTextContent("Ada");
  expect(identity).toHaveTextContent(profile.email);
  expect(identity).toBeVisible();
  expect(within(menu).queryByRole("radiogroup")).not.toBeInTheDocument();
  expect(
    within(screen.getByRole("contentinfo")).getByRole("radiogroup", {
      name: "Language",
    }),
  ).toBeVisible();
  const profileItem = () =>
    screen.getByRole("menuitem", { name: "Profile and preferences" });
  const signOut = () => screen.getByRole("menuitem", { name: "Sign out" });
  expect(profileItem()).toHaveFocus();
  expect(signOut()).toBeVisible();
  fireEvent.click(document.body);
  expect(trigger).toHaveAttribute("aria-expanded", "false");
  expect(trigger).toHaveFocus();
  openAccountMenu();
  const outside = screen.getByRole("radio", { name: "English" });
  act(() => outside.focus());
  expect(trigger).toHaveAttribute("aria-expanded", "false");
  expect(outside).toHaveFocus();
  fireEvent.keyDown(trigger, { key: "ArrowUp" });
  expect(signOut()).toHaveFocus();
  fireEvent.keyDown(signOut(), { key: "ArrowDown" });
  expect(profileItem()).toHaveFocus();
  fireEvent.keyDown(profileItem(), { key: "End" });
  expect(signOut()).toHaveFocus();
  fireEvent.keyDown(signOut(), { key: "Home" });
  expect(profileItem()).toHaveFocus();
  fireEvent.keyDown(profileItem(), { key: "Escape" });
  expect(trigger).toHaveFocus();
  expect(trigger).toHaveAttribute("aria-expanded", "false");
  fireEvent.keyDown(trigger, { key: "ArrowDown" });
  expect(profileItem()).toHaveFocus();
  fireEvent.keyDown(profileItem(), { key: "Tab" });
  expect(trigger).toHaveAttribute("aria-expanded", "false");
  openAccountMenu();
  fireEvent.click(profileItem());
  expect(await screen.findByRole("heading", { name: "Profile" })).toBeVisible();
  expect(screen.queryByRole("menu")).not.toBeInTheDocument();
  expect(
    screen.queryByRole("button", { name: "Resend verification email" }),
  ).not.toBeInTheDocument();
});

it("previews identity edits, focuses an invalid name and submits only valid changes", async () => {
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(Response.json(profile))
    .mockResolvedValueOnce(
      Response.json({
        ...profile,
        displayName: "Zoé Rivera",
        weekStart: "SUNDAY",
      }),
    );
  await show("/app/settings/profile", fetch);
  const field = await screen.findByRole("textbox", { name: "Display name" });
  const save = screen.getByRole("button", { name: "Save changes" });
  expect(screen.getByText("Email verified")).toBeVisible();
  expect(screen.getByText("No pending changes")).toBeVisible();
  expect(save).toBeDisabled();
  for (const name of [
    "Change password",
    "Change email",
    "Active sessions",
    "Delete my account",
  ]) {
    expect(screen.getByRole("button", { name })).toBeEnabled();
  }
  expect(screen.getByRole("button", { name: "Export my data" })).toBeEnabled();
  fireEvent.change(field, { target: { value: " ".repeat(5) } });
  fireEvent.click(save);
  expect(field).toHaveFocus();
  expect(field).toHaveAttribute("aria-invalid", "true");
  expect(fetch).toHaveBeenCalledTimes(1);
  fireEvent.change(field, { target: { value: "  Zoe\u0301 Rivera  " } });
  expect(
    screen.getByRole("heading", { name: "Zoe\u0301 Rivera" }),
  ).toBeVisible();
  expect(screen.getByRole("img", { name: "Avatar preview" })).toHaveTextContent(
    "ZR",
  );
  expect(screen.getByText("Unsaved changes")).toBeVisible();
  expect(
    screen.getByRole("button", { name: /Account menu Ada/ }),
  ).toBeVisible();
  fireEvent.click(screen.getByRole("radio", { name: "Sunday" }));
  fireEvent.click(save);
  expect(await screen.findByText("Changes saved.")).toBeVisible();
  expect(fetch).toHaveBeenCalledTimes(2);
  expect(fetch).toHaveBeenNthCalledWith(
    2,
    "/api/v1/me/profile",
    expect.objectContaining({
      method: "PATCH",
      body: JSON.stringify({ displayName: "Zoé Rivera", weekStart: "SUNDAY" }),
    }),
  );
  expect(
    screen.getByRole("button", { name: /Account menu Zoé Rivera/ }),
  ).toBeVisible();
  expect(save).toBeDisabled();
});

it("previews avatar choices, saves them, and resets to initials", async () => {
  let stored = { ...profile, displayName: "Ada Lovelace" };
  const fetch = vi
    .fn()
    .mockImplementation((_path: string, options: RequestInit) => {
      if (options.method === "PATCH")
        stored = { ...stored, ...JSON.parse(String(options.body)) };
      return Promise.resolve(Response.json(stored));
    });
  await show("/app/settings/profile", fetch);
  const preview = await screen.findByRole("img", { name: "Avatar preview" });
  expect(preview).toHaveTextContent("AL");
  const initial = screen.getByRole("radio", { name: "Use initials" });
  const owl = screen.getByRole("radio", { name: "Owl" });
  expect(initial).toBeChecked();
  expect(owl).toHaveAttribute("type", "radio");
  expect(owl).toHaveAttribute("name", initial.getAttribute("name"));
  owl.focus();
  expect(owl).toHaveFocus();
  fireEvent.keyDown(owl, { key: " " });
  // jsdom does not synthesize a native radio click for Space.
  fireEvent.click(owl);
  expect(owl).toBeChecked();
  expect(preview).not.toHaveTextContent("AL");
  fireEvent.click(screen.getByRole("radio", { name: "Plum" }));
  expect(preview).toHaveAttribute("data-avatar-color", "plum");
  fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
  expect(await screen.findByText("Changes saved.")).toBeVisible();
  expect(stored).toMatchObject({ avatarIcon: "owl", avatarColor: "plum" });
  fireEvent.click(initial);
  expect(preview).toHaveTextContent("AL");
  expect(preview).toHaveAttribute("data-avatar-color", "green");
  fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
  await waitFor(() =>
    expect(stored).toMatchObject({ avatarIcon: null, avatarColor: null }),
  );
});

it("keeps a single language editor in profile and saves it with the form", async () => {
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(Response.json(profile))
    .mockResolvedValueOnce(
      Response.json({ ...profile, preferredLocale: "es" }),
    );
  const router = await show("/app/settings/profile", fetch);
  await screen.findByRole("heading", { name: "Profile" });
  const client = router.options.context.queryClient;
  const keys = [
    categoryKeys.list("personal", "EXPENSE"),
    ["finance", "personal", "activity-categories"],
    transactionsKey("personal"),
    ["finance", "personal", "transaction", "id"],
    budgetKeys.detail("personal", "personal", "id"),
    obligationKeys.summary("personal", "a", "b", "c", "d"),
  ];
  for (const key of keys) client.setQueryData(key, ["Food"]);
  const language = screen.getByRole("radiogroup", { name: "Language" });
  expect(screen.getByRole("main")).toContainElement(language);
  fireEvent.click(within(language).getByRole("radio", { name: "Español" }));
  expect(fetch).toHaveBeenCalledTimes(1);
  fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
  await waitFor(() =>
    expect(document.documentElement).toHaveAttribute("lang", "es"),
  );
  await screen.findByText("Cambios guardados.");
  for (const key of keys) expect(client.getQueryData(key)).toBeUndefined();
  expect(fetch).toHaveBeenCalledWith(
    "/api/v1/me/profile",
    expect.objectContaining({
      method: "PATCH",
      body: expect.stringContaining('"preferredLocale":"es"'),
    }),
  );
});

it("rolls back the optimistic profile, retains the draft, and honors Retry-After", async () => {
  let complete: (value: Response) => void = () => {};
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(Response.json(profile))
    .mockImplementationOnce(
      () =>
        new Promise<Response>((resolve) => {
          complete = resolve;
        }),
    );
  const router = await show("/app/settings/profile", fetch);
  const name = await screen.findByRole("textbox", { name: "Display name" });
  fireEvent.change(name, { target: { value: "Grace Hopper" } });
  fireEvent.click(
    screen.getByRole("checkbox", { name: "Hide amounts on open" }),
  );
  const save = screen.getByRole("button", { name: "Save changes" });
  fireEvent.click(save);
  await screen.findByLabelText(/Account menu Grace Hopper/);
  expect(screen.getByText("Saving changes…")).toBeVisible();
  expect(save).toHaveAttribute("aria-busy", "true");
  expect(name).toBeDisabled();
  await act(async () =>
    complete(
      new Response(null, { status: 429, headers: { "Retry-After": "60" } }),
    ),
  );
  expect(await screen.findByLabelText(/Account menu Ada/)).toBeVisible();
  expect(name).toHaveValue("Grace Hopper");
  expect(
    screen.getByRole("checkbox", { name: "Hide amounts on open" }),
  ).toBeChecked();
  expect(save).toBeDisabled();
  expect(router.options.context.queryClient.getQueryData(profileKey)).toEqual(
    profile,
  );
});

it("uses an email initial and resends verification from the signed-in profile", async () => {
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(
      Response.json({ ...profile, emailVerified: false, displayName: null }),
    )
    .mockResolvedValueOnce(new Response(null, { status: 202 }));
  await show("/app/settings/profile", fetch);
  expect(
    await screen.findByRole("img", { name: "Avatar preview" }),
  ).toHaveTextContent("U");
  const menu = screen.getByLabelText(/Account menu/);
  expect(menu).toHaveAccessibleName("Account menu user@example.test");
  fireEvent.click(menu);
  const identity = document.querySelector<HTMLElement>(
    ".account-menu__identity",
  )!;
  expect(within(identity).getAllByText(profile.email)).toHaveLength(1);
  expect(within(identity).getByText(profile.email)).toBeVisible();
  expect(screen.getByRole("heading", { name: profile.email })).toBeVisible();
  expect(screen.getByText("Email verification pending")).toBeVisible();
  fireEvent.keyDown(menu, { key: "Escape" });
  const resend = screen.getByRole("button", {
    name: "Resend verification email",
  });
  fireEvent.click(resend);
  await waitFor(() => expect(resend).not.toBeInTheDocument());
  expect(fetch).toHaveBeenCalledWith(
    "/api/v1/auth/email-verification/resend",
    expect.objectContaining({ method: "POST", credentials: "same-origin" }),
  );
});

it("lets the per-tab privacy override take precedence over the profile after remount", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () =>
      Response.json({ ...profile, hideAmountsByDefault: true }),
    ),
  );
  const atProfile = async (userId = "owner") => {
    const router = makeRouter(
      "en",
      createMemoryHistory({ initialEntries: ["/app/settings/profile"] }),
    );
    const client = router.options.context.queryClient;
    client.setQueryData(sessionIdentityQuery.queryKey, {
      legalVersion: "2026-12-24",
      preferredLocale: "es" as const,
      legalAcceptanceRequired: false,
      userId,
      expiresAt: "2030-01-01T00:00:00Z",
    });
    return { ...(await renderRoute(router)), client };
  };
  const first = await atProfile();
  const toggle = await screen.findByRole("button", { name: "Show amounts" });
  expect(toggle).not.toHaveAttribute("aria-pressed");
  fireEvent.click(toggle);
  expect(toggle).toHaveAccessibleName("Hide amounts");
  first.unmount();
  const reload = await atProfile();
  expect(
    await screen.findByRole("button", { name: "Hide amounts" }),
  ).toBeVisible();
  reload.unmount();
  const changed = await atProfile("another-user");
  expect(
    await screen.findByRole("button", { name: "Show amounts" }),
  ).toBeVisible();
  fireEvent.click(screen.getByRole("button", { name: "Show amounts" }));
  changed.unmount();
  await clearSessionCache(changed.client);
  expect(sessionStorage.getItem("amuniva:hide-amounts")).toBeNull();
  await atProfile("another-user");
  expect(
    await screen.findByRole("button", { name: "Show amounts" }),
  ).toBeVisible();
});

it("skips directly to the public main and focuses the next route heading", async () => {
  const router = await show("/login", vi.fn());
  const main = await screen.findByRole("main");
  fireEvent.click(screen.getByRole("link", { name: "Ir al contenido" }));
  expect(main).toHaveFocus();
  await act(() => router.navigate({ to: "/register" }));
  const heading = await screen.findByRole("heading", {
    level: 1,
    name: "Crear cuenta",
  });
  await waitFor(() => expect(heading).toHaveFocus());
  expect(document.title).toMatch(/Amuniva/);
});

it("keeps marketing opt-in independent of household email changes", async () => {
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(Response.json(profile))
    .mockResolvedValueOnce(
      Response.json({ ...profile, householdEmails: false }),
    );
  await show("/app/settings/profile", fetch);
  const notices = await screen.findByRole("checkbox", { name: /Tell me when/ });
  expect(notices).toBeChecked();
  expect(
    screen.getByRole("checkbox", { name: /I want to receive/ }),
  ).not.toBeChecked();
  fireEvent.click(notices);
  fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
  expect(await screen.findByText("Changes saved.")).toBeVisible();
  expect(fetch).toHaveBeenNthCalledWith(
    2,
    "/api/v1/me/profile",
    expect.objectContaining({
      method: "PATCH",
      body: JSON.stringify({ householdEmails: false }),
    }),
  );
});

it("keeps the public 404 focused and offers a localized way home", async () => {
  await show("/missing-page", vi.fn());
  const heading = await screen.findByRole("heading", {
    name: "Página no encontrada",
  });
  await waitFor(() => expect(heading).toHaveFocus());
  expect(screen.getByRole("link", { name: "Inicio" })).toHaveAttribute(
    "href",
    "/",
  );
  fireEvent.click(screen.getByRole("radio", { name: "English" }));
  expect(screen.getByRole("heading", { name: "Page not found" })).toBeVisible();
  expect(screen.getByRole("link", { name: "Home" })).toHaveAttribute(
    "href",
    "/",
  );
});

it.each([
  ["/login", "current-password"],
  ["/register", "new-password"],
])(
  "identifies the account and password for autofill on %s",
  async (path, password) => {
    await show(path, vi.fn());
    expect(await screen.findByLabelText("Correo electrónico")).toHaveAttribute(
      "autocomplete",
      "username",
    );
    expect(screen.getByLabelText("Contraseña")).toHaveAttribute(
      "autocomplete",
      password,
    );
    if (path === "/register") {
      expect(screen.getByLabelText("Confirmar contraseña")).toHaveAttribute(
        "autocomplete",
        "new-password",
      );
    }
  },
);

it("focuses the generic recovery result and removes the request instructions", async () => {
  await show(
    "/forgot-password",
    vi.fn().mockResolvedValue(new Response(null, { status: 202 })),
  );
  const email = await screen.findByLabelText("Correo electrónico");
  expect(email).toHaveAttribute("autocomplete", "email");
  fireEvent.change(email, { target: { value: "user@example.test" } });
  fireEvent.click(screen.getByRole("button", { name: "Enviar enlace" }));
  const heading = await screen.findByRole("heading", {
    name: "Revisa tu correo",
  });
  await waitFor(() => expect(heading).toHaveFocus());
  expect(screen.queryByText(/Te enviaremos un enlace/)).toBeNull();
  expect(screen.getByText(/Si el correo está asociado/)).toBeVisible();
  fireEvent.click(screen.getByRole("radio", { name: "English" }));
  expect(
    screen.getByRole("heading", { name: "Check your email" }),
  ).toBeVisible();
});

it("keeps the public login on the second step until verification succeeds", async () => {
  const fetch = vi.fn((path: string) => {
    if (path.endsWith("/auth/login"))
      return Promise.resolve(new Response(null, { status: 202 }));
    if (path.endsWith("/auth/login/verify"))
      return Promise.resolve(new Response(null, { status: 204 }));
    if (path.endsWith("/me/profile"))
      return Promise.resolve(Response.json(profile));
    return Promise.resolve(new Response(null, { status: 404 }));
  });
  const router = await show("/login", fetch);
  fireEvent.change(await screen.findByLabelText("Correo electrónico"), {
    target: { value: "user@example.test" },
  });
  fireEvent.change(screen.getByLabelText("Contraseña"), {
    target: { value: "password-fixture" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Iniciar sesión" }));
  const code = await screen.findByLabelText("Código de verificación");
  expect(code).toHaveFocus();
  expect(code).toHaveAttribute("autocomplete", "one-time-code");
  expect(code).toHaveAttribute("inputmode", "numeric");
  expect(router.state.location.pathname).toBe("/login");
  expect(fetch).toHaveBeenCalledTimes(1);
  expect(screen.queryByLabelText("Contraseña")).toBeNull();
  fireEvent.click(
    screen.getByRole("button", { name: "Usar un código de recuperación" }),
  );
  const recovery = screen.getByLabelText("Código de recuperación");
  expect(recovery).toHaveFocus();
  fireEvent.change(recovery, { target: { value: "A".repeat(26) } });
  fireEvent.click(screen.getByRole("button", { name: "Iniciar sesión" }));
  await screen.findByRole("heading", { name: "Hello, Ada" });
  expect(fetch).toHaveBeenCalledWith(
    "/api/v1/auth/login/verify",
    expect.objectContaining({
      body: JSON.stringify({ email: profile.email, code: "A".repeat(26) }),
    }),
  );
});

it("shows each household blocker without asking for credentials", async () => {
  const fetch = vi.fn(async (input: Request | string) => {
    const url = typeof input === "string" ? input : input.url;
    if (url.endsWith("/me/deletion"))
      return Response.json({
        status: "ACTIVE",
        blockers: [
          "DELETION_LAST_ADMIN",
          "DELETION_BALANCE",
          "DELETION_PAYMENT",
          "DELETION_TASK",
        ],
      });
    if (url.endsWith("/me/totp")) return Response.json({ enabled: true });
    return Response.json(profile);
  });
  setTestFetch(async (input) => fetch(input as Request));
  await show("/app/settings/profile", fetch);
  fireEvent.click(
    await screen.findByRole("button", { name: "Delete my account" }),
  );
  expect(
    await screen.findByRole("link", {
      name: /Assign another household administrator/,
    }),
  ).toHaveAttribute("href", "/app/household");
  expect(
    screen.getByRole("link", { name: /Resolve pending household tasks/ }),
  ).toHaveAttribute("href", "/app/inbox");
  expect(
    screen.getByRole("link", { name: /Settle outstanding balances/ }),
  ).toHaveAttribute("href", "/app#former-balances");
  expect(
    screen.getByRole("link", { name: /Confirm or resolve pending payments/ }),
  ).toBeVisible();
  expect(screen.queryByLabelText("Current password")).not.toBeInTheDocument();
});

it.each([
  ["/terms", "Términos", "Terms"],
  ["/privacy", "Política de privacidad", "Privacy Policy"],
])(
  "shows bilingual public documents at %s without session requests",
  async (path, spanish, english) => {
    const fetch = vi.fn();
    await show(path, fetch);
    expect(await screen.findByRole("heading", { name: spanish })).toBeVisible();
    expect(screen.getByText(/2026-12-24/)).toBeVisible();
    const contents = screen.getByRole("navigation", { name: "En esta página" });
    for (const a of within(contents).getAllByRole("link")) {
      expect(document.querySelector(a.getAttribute("href")!)).toHaveTextContent(
        a.textContent!,
      );
    }
    fireEvent.click(screen.getByRole("radio", { name: "English" }));
    expect(await screen.findByRole("heading", { name: english })).toBeVisible();
    expect(
      screen.getByRole("navigation", { name: "On this page" }),
    ).toBeVisible();
    expect(fetch).not.toHaveBeenCalled();
  },
);
