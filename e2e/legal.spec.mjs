import { randomUUID } from "node:crypto";
import { test, expect } from "@playwright/test";
import { audit, get, origin } from "./household-helpers.mjs";

test.use({
  baseURL: origin,
  locale: "es-SV",
  launchOptions: { executablePath: process.env.CHROMIUM_PATH },
});

async function pauseEntry(page) {
  await page.addInitScript(() => {
    document.addEventListener("animationstart", (event) => {
      if (
        !event.target.matches(
          ".public-content, .legal-body, .ui-dialog[open]:not([data-closing]):has(.legal-reader)",
        )
      )
        return;
      for (const animation of event.target.getAnimations()) {
        animation.pause();
        animation.currentTime = animation.effect.getTiming().duration / 2;
      }
    });
  });
}

test("registration requires a separate acceptance and preserves input when reading", async ({
  page,
}) => {
  await pauseEntry(page);
  await page.goto("/register");
  const accept = page.getByRole("checkbox", {
    name: "Acepto los Términos y la Política de privacidad",
  });
  await expect(accept).not.toBeChecked();
  await audit(page, "registro en movimiento", true);
  const email = randomUUID() + "@example.test";
  const password = randomUUID();
  await page.locator('[name="email"]').fill(email);
  for (const field of ["password", "confirmPassword"])
    await page.locator('[name="' + field + '"]').fill(password);
  const create = page.getByRole("button", { name: "Crear cuenta" });
  await create.click();
  await expect(accept).toBeFocused();
  await audit(page, "registro sin aceptación");
  await accept.check();
  const terms = page.locator("form").getByRole("link", { name: "Términos" });
  await terms.click();
  const dialog = page.getByRole("dialog", { name: "Términos" });
  await expect(
    dialog.getByRole("heading", { name: "Qué ofrece Amuniva" }),
  ).toBeVisible();
  await expect(page).toHaveURL(origin + "/register");
  await audit(page, "términos en movimiento", true);
  const opened = page.waitForEvent("popup");
  await dialog.getByRole("link", { name: "Abrir en página completa" }).click();
  const other = await opened;
  await expect(
    other.getByRole("heading", { name: "Términos", exact: true }),
  ).toBeVisible();
  await other.close();
  await dialog.getByRole("button", { name: "Cerrar" }).click();
  await expect(terms).toBeFocused();
  await expect(accept).toBeChecked();
  await expect(page.locator('[name="email"]')).toHaveValue(email);
  const response = page.waitForResponse((r) =>
    r.url().endsWith("/auth/register"),
  );
  await create.click();
  const registration = await response;
  expect(registration.status()).toBe(202);
  expect(registration.request().postDataJSON().locale).toBe("es");
  await expect(page.getByText(/Si el registro/)).toBeVisible();
});

for (const [path, spanish, english] of [
  ["/terms", "Términos", "Terms"],
  ["/privacy", "Política de privacidad", "Privacy Policy"],
]) {
  test("public sections, language and contrast " + path, async ({ page }) => {
    await pauseEntry(page);
    await page.goto(path);
    await expect(page.locator("h1")).toHaveText(spanish);
    await audit(page, spanish, true);
    await page.getByRole("navigation").getByRole("link").last().click();
    await expect(page.locator("h2:target")).toBeInViewport();
    await page.getByRole("radio", { name: "English" }).check();
    await expect(page.locator("h1")).toHaveText(english);
    await audit(page, english);
  });
}

test.describe("account language", () => {
  test.use({ locale: "en-US" });
  test("Spanish default, explicit links and persistent public choices", async ({
    page,
    context,
  }) => {
    await page.goto("/login");
    await expect(page.locator("h1")).toHaveText("Iniciar sesión");
    await page.goto("/register?lang=en");
    await expect(page.locator("h1")).toHaveText("Create account");
    await page.getByRole("radio", { name: "Español" }).check();
    await page.goto("/login");
    await expect(page.locator("h1")).toHaveText("Iniciar sesión");
    await page.getByRole("radio", { name: "English" }).check();
    await page.reload();
    await expect(page.locator("h1")).toHaveText("Sign in");
    const other = await context.newPage();
    await other.goto("/login");
    await expect(other.locator("h1")).toHaveText("Sign in");
    await other.goto("/terms?lang=es");
    await expect(other.locator("h1")).toHaveText("Términos");
    await other.close();
    await page.goto("/terms");
    await expect(page.locator("h1")).toHaveText("Terms");
  });

  test("a prior version blocks access until renewed", async ({ page }) => {
    const password = process.env.AMUNIVA_E2E_LEGACY_PASSWORD;
    if (!password)
      throw new Error("Run the isolated test-web-stack.sh fixture");
    await page.addInitScript(() => {
      new MutationObserver((_, observer) => {
        const heading = document.querySelector(".public-content h1");
        if (
          location.pathname !== "/legal-acceptance" ||
          !document.querySelector(".legal-checkbox") ||
          !heading
        )
          return;
        window.firstGate = [
          heading.textContent,
          document.documentElement.lang,
          document.title,
        ];
        observer.disconnect();
      }).observe(document, { childList: true, subtree: true });
    });
    await page.goto("/login");
    await page.getByRole("radio", { name: "English" }).check();
    await page.reload();
    await page.locator('[name="email"]').fill("legacy-legal@example.test");
    await page.locator('[name="password"]').fill(password);
    await page.getByRole("button", { name: "Sign in" }).click();
    await expect(page).toHaveURL(origin + "/legal-acceptance");
    await expect(page.getByRole("checkbox")).not.toBeChecked();
    expect(await page.evaluate(() => window.firstGate)).toEqual([
      "Revisa los textos vigentes",
      "es",
      "Revisa los textos vigentes · Amuniva",
    ]);
    expect(await get(page, "auth/session")).toMatchObject({
      preferredLocale: "es",
      legalAcceptanceRequired: true,
    });
    const footer = page.getByRole("contentinfo");
    const popup = page.waitForEvent("popup");
    await footer.getByRole("link", { name: "Términos" }).click();
    const terms = await popup;
    await expect(terms.locator("h1")).toHaveText("Términos");
    await terms.close();
    await footer.getByRole("radio", { name: "English" }).check();
    await expect(page.locator("html")).toHaveAttribute("lang", "en");
    await expect(
      page.getByRole("heading", { name: "Account and security" }),
    ).toBeVisible();
    await expect(
      footer.getByRole("link", { name: "Privacy Policy" }),
    ).toHaveAttribute("href", "/privacy?lang=en");
    await footer.getByRole("radio", { name: "Español" }).check();
    const publicPage = await page.context().newPage();
    await publicPage.goto("/terms");
    await expect(publicPage.locator("h1")).toHaveText("Términos");
    await publicPage.close();
    expect((await page.request.get("/api/v1/spaces")).status()).toBe(403);
    await page.getByRole("button", { name: "Exportar mis datos" }).click();
    await expect(page.getByRole("dialog")).toBeVisible();
    await page.keyboard.press("Escape");
    await page.getByRole("button", { name: "Eliminar mi cuenta" }).click();
    await expect(page.locator(".deletion-panel")).toBeVisible();
    await page
      .getByRole("button", { name: "Eliminar mi cuenta", exact: true })
      .click();
    await audit(page, "aceptación");
    const accept = page.getByRole("checkbox");
    await accept.check();
    const privacy = page
      .locator("form")
      .getByRole("link", { name: "Política de privacidad" });
    await privacy.click();
    const dialog = page.getByRole("dialog", { name: "Política de privacidad" });
    await expect(
      dialog.getByRole("heading", { name: "Quién trata tus datos" }),
    ).toBeVisible();
    await expect(page).toHaveURL(origin + "/legal-acceptance");
    await audit(page, "política de privacidad en el formulario");
    const last = dialog.getByRole("heading").last();
    await last.scrollIntoViewIfNeeded();
    await expect(last).toBeInViewport();
    await expect(
      dialog.getByRole("button", { name: "Cerrar" }),
    ).toBeInViewport();
    await page.keyboard.press("Escape");
    await expect(privacy).toBeFocused();
    await expect(accept).toBeChecked();
    await expect(page).toHaveURL(origin + "/legal-acceptance");
    await page.getByRole("button", { name: "Aceptar y continuar" }).click();
    await expect(page).toHaveURL(origin + "/app");
    expect((await get(page, "auth/session")).legalAcceptanceRequired).toBe(
      false,
    );
    expect((await get(page, "me/profile")).marketingEmails).toBe(false);
    if (process.env.AMUNIVA_E2E_PLUS_STATE)
      await page
        .context()
        .storageState({ path: process.env.AMUNIVA_E2E_PLUS_STATE });
  });
});
