import { setTestFetch } from "./features/movement-form/test-request";
import { createMemoryHistory } from "@tanstack/react-router";
import { act, fireEvent, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { renderRoute } from "./render-route.test-support";
import { makeRouter } from "./router";

async function show(
  path: string,
  fetch: ReturnType<typeof vi.fn>,
  token?: string,
) {
  vi.stubGlobal("fetch", fetch);
  const router = makeRouter(
    "es",
    createMemoryHistory({ initialEntries: [path] }),
    token ? { path, token } : undefined,
  );
  await renderRoute(router);
  return router;
}

it("shows only the configured contact when registration is private", async () => {
  setTestFetch(async () =>
    Response.json({
      invitationRequired: true,
      supportEmail: "beta@example.test",
    }),
  );
  const fetch = vi.fn();
  await show("/register", fetch);
  expect(
    await screen.findByRole("heading", {
      name: "Amuniva está en beta privada",
    }),
  ).toBeVisible();
  expect(
    screen.getByRole("link", { name: "beta@example.test" }),
  ).toHaveAttribute("href", "mailto:beta@example.test");
  expect(screen.queryByLabelText("Correo electrónico")).toBeNull();
  expect(fetch).not.toHaveBeenCalled();
});

it.each(["beta", "household"])(
  "sends a %s proof only in the registration body",
  async (kind) => {
    const token = "invitation-fixture";
    const fetch = vi
      .fn()
      .mockResolvedValue(new Response(null, { status: 202 }));
    setTestFetch(async () =>
      Response.json({
        invitationRequired: true,
        supportEmail: "beta@example.test",
      }),
    );
    if (kind === "household")
      sessionStorage.setItem("amuniva.household-invitation-token", token);
    const router = await show(
      kind === "beta"
        ? "/register"
        : "/login?redirect=%2Fhousehold-invitations",
      fetch,
      kind === "beta" ? token : undefined,
    );
    if (kind === "household")
      fireEvent.click(
        await screen.findByRole("link", { name: "Crear cuenta" }),
      );
    await screen.findByRole("heading", { name: "Crear cuenta" });
    const checkNotice = () => {
      expect(screen.getByText(/invitaciones duran 7 días/)).toBeVisible();
      expect(
        screen.getByRole("link", { name: "beta@example.test" }),
      ).toHaveAttribute("href", "mailto:beta@example.test");
    };
    checkNotice();
    fireEvent.change(await screen.findByLabelText("Correo electrónico"), {
      target: { value: "invited@example.test" },
    });
    for (const name of ["Contraseña", "Confirmar contraseña"])
      fireEvent.change(screen.getByLabelText(name), {
        target: { value: "valid password" },
      });
    fireEvent.click(await screen.findByRole("checkbox"));
    fireEvent.click(screen.getByRole("button", { name: "Crear cuenta" }));
    await screen.findByRole("heading", { name: "Revisa tu correo" });
    checkNotice();
    expect(screen.queryByLabelText("Contraseña")).toBeNull();
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(fetch).toHaveBeenCalledWith(
      "/api/v1/auth/register",
      expect.objectContaining({
        body: expect.stringContaining('"invitationToken":"invitation-fixture"'),
      }),
    );
    expect(router.options.context.getToken()).toBeUndefined();
    if (kind === "household")
      expect(sessionStorage.getItem("amuniva.household-invitation-token")).toBe(
        token,
      );
  },
);

it("removes and handles a pasted fragment in an open registration tab", async () => {
  setTestFetch(async () =>
    Response.json({
      invitationRequired: true,
      supportEmail: "help@example.test",
    }),
  );
  await show("/register", vi.fn());
  await screen.findByRole("heading", { name: "Amuniva está en beta privada" });
  try {
    await act(async () => {
      window.history.replaceState(null, "", "/register#token=fixture");
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    });
    expect(window.location.hash).toBe("");
    expect(
      await screen.findByRole("heading", { name: "Crear cuenta" }),
    ).toBeVisible();
  } finally {
    window.history.replaceState(null, "", "/");
  }
});

it("sends the language visible after a manual switch at registration", async () => {
  setTestFetch(async () =>
    Response.json({
      invitationRequired: false,
      supportEmail: "help@example.test",
    }),
  );
  const fetch = vi.fn().mockResolvedValue(new Response(null, { status: 202 }));
  await show("/register", fetch);
  fireEvent.click(await screen.findByRole("radio", { name: "English" }));
  fireEvent.change(await screen.findByLabelText("Email address"), {
    target: { value: "test@example.test" },
  });
  for (const name of ["Password", "Confirm password"]) {
    fireEvent.change(screen.getByLabelText(name), {
      target: { value: "valid password" },
    });
  }
  fireEvent.click(await screen.findByRole("checkbox"));
  fireEvent.click(screen.getByRole("button", { name: "Create account" }));
  await screen.findByRole("heading", { name: "Check your email" });
  expect(fetch).toHaveBeenCalledWith(
    "/api/v1/auth/register",
    expect.objectContaining({ body: expect.stringContaining('"locale":"en"') }),
  );
});
