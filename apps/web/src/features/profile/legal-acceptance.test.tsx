import { setTestFetch } from "../movement-form/test-request";
import { notifyManager } from "@tanstack/react-query";
import { createMemoryHistory } from "@tanstack/react-router";
import { act, fireEvent, screen, within } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { publicLocale, rememberPublicLocale } from "../../lib/public-locale";
import { legalVersion } from "../../lib/legal";
import { profileKey, sessionIdentityQuery } from "../../lib/profile";
import { renderRoute } from "../../render-route.test-support";
import { makeRouter } from "../../router";

it.each([
  {
    stored: "en",
    account: "es",
    title: "Revisa los textos vigentes",
    checkbox: "Acepto los Términos y la Política de privacidad",
    security: "Cuenta y seguridad",
    language: "Español",
    alternate: "English",
    actions: ["Cerrar sesión", "Exportar mis datos", "Eliminar mi cuenta"],
  },
  {
    stored: "es",
    account: "en",
    title: "Review the current documents",
    checkbox: "I accept the Terms and the Privacy Policy",
    security: "Account and security",
    language: "English",
    alternate: "Español",
    actions: ["Sign out", "Export my data", "Delete my account"],
  },
] as const)(
  "uses $account on the legal gate with a $stored device preference and honors manual changes",
  async ({
    stored,
    account,
    title,
    checkbox,
    security,
    language,
    alternate,
    actions,
  }) => {
    const fetch = vi.fn(async () =>
      Response.json(
        { error: { code: "LEGAL_ACCEPTANCE_REQUIRED", message: "Pending" } },
        { status: 403 },
      ),
    );
    vi.stubGlobal("fetch", fetch);
    setTestFetch(async (input) => {
      expect(new URL((input as Request).url).pathname).toBe(
        "/api/v1/auth/session",
      );
      return Response.json({
        userId: "owner",
        preferredLocale: account,
        legalVersion,
        legalAcceptanceRequired: true,
        expiresAt: "2030-01-01T00:00:00Z",
      });
    });
    rememberPublicLocale(stored);
    const router = makeRouter(
      publicLocale(""),
      createMemoryHistory({ initialEntries: ["/app/settings/profile"] }),
    );
    await renderRoute(router);
    expect(await screen.findByRole("heading", { name: title })).toBeVisible();
    expect(router.state.location.pathname).toBe("/legal-acceptance");
    expect(document.title).toContain(title);
    expect(document.documentElement.lang).toBe(account);
    expect(screen.getByRole("checkbox", { name: checkbox })).not.toBeChecked();
    expect(screen.getByRole("heading", { name: security })).toBeVisible();
    for (const name of actions)
      expect(screen.getByRole("button", { name })).toBeVisible();
    const footer = within(screen.getByRole("contentinfo"));
    expect(footer.getByRole("radio", { name: language })).toBeChecked();
    for (const link of screen
      .getAllByRole("link")
      .filter((a) => a.getAttribute("target") === "_blank"))
      expect(link.getAttribute("href")).toMatch(
        new RegExp("lang=" + account + "$"),
      );
    const client = router.options.context.queryClient;
    expect(client.getQueryData(profileKey)).toBeUndefined();
    fireEvent.click(footer.getByRole("radio", { name: alternate }));
    await act(() =>
      client.invalidateQueries({ queryKey: sessionIdentityQuery.queryKey }),
    );
    expect(document.documentElement.lang).toBe(stored);
    expect(footer.getByRole("radio", { name: alternate })).toBeChecked();
    fireEvent.click(footer.getByRole("radio", { name: language }));
    expect(publicLocale("")).toBe(account);
    expect(fetch).toHaveBeenCalledTimes(1);
  },
);

const session = {
  userId: "owner",
  preferredLocale: "es",
  legalVersion,
  legalAcceptanceRequired: true,
  expiresAt: "2030-01-01T00:00:00Z",
} as const;

function gate(locale: "es" | "en" = "en") {
  return makeRouter(
    locale,
    createMemoryHistory({ initialEntries: ["/legal-acceptance"] }),
  );
}

function failure(status = 500) {
  return Response.json(
    { error: { code: "UNEXPECTED_ERROR", message: "Failure" } },
    { status },
  );
}

function expectPublicGate() {
  expect(screen.getByRole("main")).toBeVisible();
  expect(screen.getByRole("contentinfo")).toBeVisible();
  expect(document.title).toBe("Review the current documents · Amuniva");
  expect(document.documentElement.lang).toBe("en");
  expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
}

it.each([true, false])(
  "waits for a confirmed session and preserves the public layout (cached: %s)",
  async (cached) => {
    const router = gate();
    const client = router.options.context.queryClient;
    if (cached) client.setQueryData(sessionIdentityQuery.queryKey, session);
    let resolve!: (response: Response) => void;
    const pending = new Promise<Response>((done) => {
      resolve = done;
    });
    setTestFetch(() => pending);
    document.title = "Previous page";
    document.documentElement.lang = "es";
    await renderRoute(router);
    expectPublicGate();
    resolve(failure());
    const retry = await screen.findByRole("button", { name: "Try again" });
    expectPublicGate();
    setTestFetch(async () => Response.json(session));
    fireEvent.click(retry);
    expect(await screen.findByRole("checkbox")).toBeVisible();
    expect(document.documentElement.lang).toBe("es");
    expect(document.title).toBe("Revisa los textos vigentes · Amuniva");
  },
);

it("preserves a confirmed gate on background failure and redirects on 401", async () => {
  const router = gate();
  setTestFetch(async () => Response.json(session));
  await renderRoute(router);
  const checkbox = await screen.findByRole("checkbox");
  fireEvent.click(checkbox);
  const client = router.options.context.queryClient;
  const refetch = () =>
    client.invalidateQueries({ queryKey: sessionIdentityQuery.queryKey });
  setTestFetch(async () => failure());
  await act(async () => {
    await refetch();
    // Let the query observer deliver the failed refresh to React.
    await new Promise<void>((resolve) => notifyManager.schedule(resolve));
  });
  expect(client.getQueryState(sessionIdentityQuery.queryKey)?.status).toBe(
    "error",
  );
  expect(screen.getByRole("checkbox")).toBeChecked();
  expect(screen.getByRole("main")).toBeVisible();
  expect(screen.getByRole("contentinfo")).toBeVisible();
  expect(document.documentElement.lang).toBe("es");
  expect(document.title).toBe("Revisa los textos vigentes · Amuniva");
  setTestFetch(async () => failure(401));
  await act(refetch);
  expect(await screen.findByRole("heading", { name: "Sign in" })).toBeVisible();
  expect(router.state.location.pathname).toBe("/login");
});

it("carries a manual choice through logout without reloading", async () => {
  setTestFetch(async () => Response.json(session));
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => new Response(null, { status: 204 })),
  );
  const router = gate("es");
  await renderRoute(router);
  await screen.findByRole("checkbox");
  fireEvent.click(screen.getByRole("radio", { name: "English" }));
  fireEvent.click(screen.getByRole("button", { name: "Sign out" }));
  expect(await screen.findByRole("heading", { name: "Sign in" })).toBeVisible();
  expect(router.state.location.pathname).toBe("/login");
  expect(document.documentElement.lang).toBe("en");
});

it("redirects on an initial 401 even with a cached session", async () => {
  const router = gate();
  router.options.context.queryClient.setQueryData(
    sessionIdentityQuery.queryKey,
    session,
  );
  setTestFetch(async () => failure(401));
  await renderRoute(router);
  expect(await screen.findByRole("heading", { name: "Sign in" })).toBeVisible();
  expect(router.state.location.pathname).toBe("/login");
  expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
});
