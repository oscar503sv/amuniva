import { createMemoryHistory, RouterProvider } from "@tanstack/react-router";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { makeRouter } from "./router";

const privateQueryKey = ["accounts"] as const;

const profile = {
  displayName: "Ada",
  email: "user@example.test",
  preferredLocale: "en",
  timeZone: "America/El_Salvador",
  emailVerified: true,
};

function show(path: string, fetch: ReturnType<typeof vi.fn>, token?: string) {
  vi.stubGlobal("fetch", fetch);
  const router = makeRouter(
    "es",
    createMemoryHistory({ initialEntries: [path] }),
    token ? { path, token } : undefined,
  );
  render(<RouterProvider router={router} />);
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
  const router = show("/app", fetch);
  expect(
    await screen.findByRole("heading", { name: "Iniciar sesión" }),
  ).toBeVisible();
  expect(router.state.location.pathname).toBe("/login");
  expect(fetch).toHaveBeenCalledWith(
    "/api/v1/me/profile",
    expect.objectContaining({ credentials: "same-origin" }),
  );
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
  const router = show("/app", fetch);
  fireEvent.click(await screen.findByRole("button", { name: "Reintentar" }));
  expect(
    await screen.findByRole("heading", { name: "My personal space" }),
  ).toBeVisible();
  expect(router.state.location.pathname).toBe("/app");
});

it("localizes the shell from the profile and lets the user switch language", async () => {
  const fetch = vi.fn().mockResolvedValue(Response.json(profile));
  show("/app", fetch);
  expect(
    await screen.findByRole("heading", { name: "My personal space" }),
  ).toBeVisible();
  const selector = screen.getByRole("combobox", { name: "Language" });
  fireEvent.change(selector, { target: { value: "es" } });
  expect(
    screen.getByRole("heading", { name: "Mi espacio personal" }),
  ).toBeVisible();
  expect(document.documentElement).toHaveAttribute("lang", "es");
  expect(
    screen.getByRole("navigation", { name: "Navegación principal" }),
  ).toBeVisible();
});

it("logs in with the documented request, then loads and clears the profile on logout", async () => {
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(new Response(null, { status: 204 }))
    .mockResolvedValueOnce(Response.json(profile))
    .mockResolvedValueOnce(new Response(null, { status: 204 }))
    .mockResolvedValueOnce(new Response(null, { status: 401 }));
  const router = show("/login", fetch);
  const { queryClient } = router.options.context;
  queryClient.setQueryData(privateQueryKey, ["previous user"]);
  fireEvent.change(await screen.findByLabelText("Correo electrónico"), {
    target: { value: "user@example.test" },
  });
  fireEvent.change(screen.getByLabelText("Contraseña"), {
    target: { value: "valid password" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Iniciar sesión" }));
  expect(await screen.findByText("user@example.test")).toBeVisible();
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
  fireEvent.click(screen.getByRole("button", { name: "Sign out" }));
  expect(
    await screen.findByRole("heading", { name: "Iniciar sesión" }),
  ).toBeVisible();
  expect(fetch).toHaveBeenNthCalledWith(
    3,
    "/api/v1/auth/logout",
    expect.objectContaining({ method: "POST" }),
  );
  expect(screen.queryByText("user@example.test")).not.toBeInTheDocument();
  expect(queryClient.getQueryData(privateQueryKey)).toBeUndefined();
  await router.navigate({ to: "/app" });
  await waitFor(() => expect(router.state.location.pathname).toBe("/login"));
});

it("posts reset with the fragment token and the newPassword field", async () => {
  const fetch = vi.fn().mockResolvedValue(new Response(null, { status: 204 }));
  const router = show("/reset-password", fetch, "test-token");
  const { queryClient } = router.options.context;
  queryClient.setQueryData(privateQueryKey, ["previous user"]);
  fireEvent.change(await screen.findByLabelText("Nueva contraseña"), {
    target: { value: "new password test" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Cambiar contraseña" }));
  expect(await screen.findByText(/Tu contraseña se actualizó/)).toBeVisible();
  expect(queryClient.getQueryData(privateQueryKey)).toBeUndefined();
  expect(fetch).toHaveBeenCalledWith(
    "/api/v1/auth/password-reset/confirm",
    expect.objectContaining({
      body: '{"newPassword":"new password test","token":"test-token"}',
    }),
  );
});

it("shows a localized missing-link error without sending a request", async () => {
  const fetch = vi.fn();
  show("/verify-email", fetch);
  expect(
    await screen.findByText("Este enlace es inválido o ya venció."),
  ).toBeVisible();
  expect(fetch).not.toHaveBeenCalled();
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
    show(path, fetch);
    fireEvent.change(await screen.findByLabelText("Correo electrónico"), {
      target: { value: "user@example.test" },
    });
    if (password)
      fireEvent.change(screen.getByLabelText("Contraseña"), {
        target: { value: password },
      });
    fireEvent.click(screen.getByRole("button", { name: title }));
    expect(await screen.findByText(confirmation)).toBeVisible();
    expect(fetch).toHaveBeenCalledWith(
      `/api/v1/auth/${endpoint}`,
      expect.objectContaining({
        method: "POST",
        body: JSON.stringify({ email: "user@example.test", password }),
      }),
    );
  },
);

it("submits the verification token and confirms success", async () => {
  const fetch = vi.fn().mockResolvedValue(new Response(null, { status: 204 }));
  show("/verify-email", fetch, "test-token");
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
  show("/register", fetch);
  fireEvent.click(await screen.findByRole("button", { name: "Crear cuenta" }));
  const email = screen.getByLabelText("Correo electrónico");
  expect(email).toHaveFocus();
  expect(email).toHaveAccessibleDescription("Completa este campo.");
  expect(fetch).not.toHaveBeenCalled();
});

it("allows a Unicode email local part supported by the API", async () => {
  const fetch = vi.fn().mockResolvedValue(new Response(null, { status: 202 }));
  show("/forgot-password", fetch);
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
  const router = show("/reset-password", fetch, "expired");
  fireEvent.change(await screen.findByLabelText("Nueva contraseña"), {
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
  const router = show("/verify-email", fetch, "expired");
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

it("offers sign-in after an invalid verification token without a session", async () => {
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(invalidToken())
    .mockResolvedValueOnce(new Response(null, { status: 401 }));
  show("/verify-email", fetch, "expired");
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
});
