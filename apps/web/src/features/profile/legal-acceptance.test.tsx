import { setTestFetch } from "../movement-form/test-request";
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
