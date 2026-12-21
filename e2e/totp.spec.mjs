import { createHmac, randomUUID } from "node:crypto";
import { test, expect } from "@playwright/test";
import AxeBuilder from "@axe-core/playwright";
import { legalVersion } from "../apps/web/src/lib/legal.ts";

const origin = process.env.AMUNIVA_E2E_ORIGIN ?? "http://localhost:18502";
if (!/^http:\/\/localhost:\d+$/.test(origin)) throw new Error("Local E2E only");
const captures = process.env.AMUNIVA_TOTP_CAPTURES;
test.use({
  baseURL: origin,
  launchOptions: { executablePath: process.env.CHROMIUM_PATH },
});

function authenticator(secret, offset = 0) {
  const bits = Array.from(secret, (letter) =>
    "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
      .indexOf(letter)
      .toString(2)
      .padStart(5, "0"),
  ).join("");
  const key = Buffer.from(bits.match(/.{8}/g).map((byte) => parseInt(byte, 2)));
  const step = Buffer.alloc(8);
  step.writeBigUInt64BE(BigInt(Math.floor(Date.now() / 30000) + offset));
  const mac = createHmac("sha1", key).update(step).digest();
  return String(
    (mac.readUInt32BE(mac[19] & 15) & 0x7fffffff) % 1000000,
  ).padStart(6, "0");
}

for (const locale of ["es", "en"]) {
  test.describe(locale, () => {
    test.use({ locale });
    test("web TOTP, recovery and revocation", async ({ page, context }) => {
      const errors = [];
      page.on("pageerror", (e) => errors.push(e.name));
      page.on("console", (m) => {
        if (m.type() === "error")
          errors.push(m.type() + " " + m.location().url.split("?")[0]);
      });
      const es = locale === "es";
      const labels = {
        factor: es ? "Verificación en dos pasos" : "Two-step verification",
        saved: es ? "Ya guardé los códigos" : "I’ve saved my codes",
        regenerate: es ? "Regenerar códigos" : "Regenerate codes",
        disable: es ? "Desactivar verificación" : "Disable verification",
        recovery: es ? "Usar un código de recuperación" : "Use a recovery code",
      };
      const email = randomUUID() + "@example.test";
      const password = randomUUID();
      const headers = { Origin: origin, "Sec-Fetch-Site": "same-origin" };
      const credentials = { headers, data: { email, password } };
      const button = (name) => page.getByRole("button", { name, exact: true });
      const panel = page.locator(".profile-security");
      const current = panel.locator('[name="currentPassword"]');
      const code = page.locator('[name="code"]');
      const submit = () =>
        page
          .locator('form:has(input[name="code"]) button[type="submit"]')
          .click();
      async function audit(stage) {
        await page.evaluate(async () => {
          await document.fonts.ready;
          await Promise.allSettled(
            document
              .getAnimations()
              .filter((a) =>
                Number.isFinite(a.effect?.getComputedTiming().endTime),
              )
              .map((a) => a.finished),
          );
        });
        const { violations } = await new AxeBuilder({ page }).analyze();
        expect(
          violations
            .filter((v) => ["critical", "serious"].includes(v.impact))
            .map((v) => v.id),
          stage,
        ).toEqual([]);
        expect(errors, stage).toEqual([]);
        if (!captures) return;
        for (const width of [390, 1440]) {
          await page.setViewportSize({
            width,
            height: width === 390 ? 844 : 960,
          });
          await expect
            .poll(() =>
              page.evaluate(
                () => document.documentElement.scrollWidth <= innerWidth,
              ),
            )
            .toBe(true);
          const path = `${captures}/${locale}-${width}-${stage}.png`;
          if (stage === "login")
            await page.screenshot({
              path,
              fullPage: true,
              animations: "disabled",
            });
          else {
            const bounds = await panel.boundingBox();
            await page.setViewportSize({
              width,
              height: Math.max(960, Math.ceil(bounds.height) + 140),
            });
            await panel.evaluate((node) =>
              node.scrollIntoView({ block: "center", behavior: "instant" }),
            );
            await page.screenshot({ path, animations: "disabled" });
          }
        }
      }
      async function signIn() {
        await page.goto("about:blank");
        await context.clearCookies();
        await page.goto("/login");
        await page.locator('[name="email"]').fill(email);
        await page.locator('[name="password"]').fill(password);
        const result = page.waitForResponse((r) =>
          r.url().endsWith("/auth/login"),
        );
        await page.locator('.auth-form button[type="submit"]').click();
        expect((await result).status()).toBe(202);
        await expect(code).toBeFocused();
        await expect(code).toHaveAttribute("inputmode", "numeric");
        await expect(code).toHaveAttribute("autocomplete", "one-time-code");
        const cookies = await context.cookies();
        expect(cookies.some((c) => c.name === "__Host-amuniva_session")).toBe(
          false,
        );
        expect(
          cookies.some(
            (c) =>
              c.name === "__Host-amuniva_challenge" &&
              c.httpOnly &&
              c.secure &&
              c.sameSite === "Strict",
          ),
        ).toBe(true);
      }
      expect(
        (
          await page.request.post("/api/v1/auth/register", {
            ...credentials,
            data: { ...credentials.data, acceptedLegalVersion: legalVersion },
          })
        ).status(),
      ).toBe(202);
      expect(
        (await page.request.post("/api/v1/auth/login", credentials)).status(),
      ).toBe(204);
      expect(
        (
          await page.request.patch("/api/v1/me/profile", {
            headers,
            data: { preferredLocale: locale },
          })
        ).status(),
      ).toBe(200);
      await page.goto("/app/settings/profile");
      await button(labels.factor).click();
      await current.fill(password);
      await panel.locator('button[type="submit"]').click();
      await expect(panel.locator(".factor-setup svg")).toBeVisible();
      await audit("setup");
      const secret = await panel.locator(".factor-setup code").textContent();
      // Confirm the current step, then authenticate with the next step in the allowed window.
      await code.fill(authenticator(secret));
      await submit();
      const codes = panel.locator(".factor-codes code");
      await expect(codes).toHaveCount(10);
      await audit("codes");
      const recovery = await codes.allTextContents();
      await button(labels.saved).click();
      await expect(codes).toHaveCount(0);
      await signIn();
      await audit("login");
      await code.fill(authenticator(secret, 1));
      await submit();
      await expect(page).toHaveURL(/\/app\/?$/);
      await signIn();
      await button(labels.recovery).click();
      await code.fill(recovery[0]);
      await submit();
      await expect(page).toHaveURL(/\/app\/?$/);
      await page.goto("/app/settings/profile");
      await button(labels.factor).click();
      await expect(panel.getByText(/: 9\./)).toBeVisible();
      await button(labels.regenerate).click();
      await current.fill(password);
      await code.fill(recovery[1]);
      await submit();
      await expect(codes).toHaveCount(10);
      const replacement = await codes.first().textContent();
      expect(recovery.includes(replacement)).toBe(false);
      await button(labels.saved).click();
      await button(labels.disable).click();
      await audit("disable");
      await current.fill(password);
      await code.fill(replacement);
      await submit();
      await expect(
        panel.getByText(
          es
            ? "Desactivaste la verificación en dos pasos."
            : "Two-step verification is off.",
        ),
      ).toBeVisible();
      expect(
        (await page.request.post("/api/v1/auth/login", credentials)).status(),
      ).toBe(204);
    });
  });
}
