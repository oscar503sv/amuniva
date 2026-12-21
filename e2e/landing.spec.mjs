import { test, expect } from "@playwright/test";
import AxeBuilder from "@axe-core/playwright";
import { es } from "../apps/web/src/legal/es.ts";
import { en } from "../apps/web/src/legal/en.ts";
import { legalVersion } from "../apps/web/src/lib/legal.ts";

const origin =
  "http://127.0.0.1:" + Number(process.env.LANDING_HOST_PORT ?? 8450);
test.use({
  baseURL: origin,
  reducedMotion: "reduce",
  launchOptions: { executablePath: process.env.CHROMIUM_PATH },
});

for (const [lang, source] of Object.entries({ es, en })) {
  test(`static ${lang} pages under Caddy`, async ({
    page,
    request,
    context,
  }) => {
    const errors = [];
    page.on("request", (r) => {
      if (
        new URL(r.url()).origin !== origin ||
        ["xhr", "fetch", "script"].includes(r.resourceType())
      )
        errors.push(r.resourceType());
    });
    page.on("requestfailed", (r) => errors.push(r.resourceType()));
    await page.exposeFunction("reportPolicyViolation", (directive) =>
      errors.push(directive),
    );
    await page.addInitScript(() =>
      document.addEventListener("securitypolicyviolation", (e) =>
        window.reportPolicyViolation(e.effectiveDirective),
      ),
    );
    const base = lang === "es" ? "/" : "/en/";
    const links = new Set();
    for (const kind of ["", "terms", "privacy", "missing"]) {
      const response = await page.goto(base + kind);
      expect(response.status()).toBe(kind === "missing" ? 404 : 200);
      const headers = response.headers();
      expect(headers["content-security-policy"]).toContain(
        "default-src 'none'",
      );
      expect(headers["set-cookie"]).toBeUndefined();
      expect(headers["strict-transport-security"]).toBeUndefined();
      await expect(page.locator("html")).toHaveAttribute("lang", lang);
      await expect(page.locator("script,form,iframe")).toHaveCount(0);
      await page.evaluate(() => document.fonts.ready);
      if (kind === "missing") {
        await expect(page.locator("main")).toContainText("404");
      } else if (kind) {
        await expect(page.locator("time")).toHaveText(legalVersion);
        const sections = await page
          .locator("article section")
          .evaluateAll((nodes) =>
            nodes.map((node) => [
              node.querySelector("h2").id,
              ...Array.from(
                node.querySelectorAll("h2,p:not(:has(a))"),
                (el) => el.textContent,
              ),
            ]),
          );
        expect(sections).toEqual(source[kind]);
      } else {
        await expect(page.locator("h1")).toHaveText(
          lang === "es" ? "Tu dinero, tu camino." : "Your money, your way.",
        );
        await expect(page.locator(".language")).toHaveAttribute(
          "href",
          lang === "es" ? "/en/" : "/",
        );
        await expect(page.locator(".plus")).toContainText(
          lang === "es" ? "Próximamente" : "Coming soon",
        );
      }
      for (const href of await page
        .locator("a")
        .evaluateAll((nodes) => nodes.map((a) => a.getAttribute("href")))) {
        if (href.startsWith("#"))
          await expect(page.locator(href)).toHaveCount(1);
        else if (href.startsWith("/")) links.add(href);
        else
          expect(href).toMatch(
            /^(mailto:support@amuniva\.com|https:\/\/www\.jurisprudencia\.gob\.sv\/.*)$/,
          );
      }
      for (const width of [320, 1440]) {
        await page.setViewportSize({ width, height: 900 });
        expect(
          await page.evaluate(() => document.documentElement.scrollWidth),
        ).toBeLessThanOrEqual(width);
        const { violations } = await new AxeBuilder({ page }).analyze();
        expect(
          violations.map((v) => [v.id, v.nodes.map((n) => n.target)]),
        ).toEqual([]);
      }
    }
    for (const href of links)
      expect((await request.get(href)).status(), href).toBe(200);
    expect(await context.cookies()).toEqual([]);
    expect(errors).toEqual([]);
  });
}

test("discovery, cache and static boundary", async ({ request }) => {
  const sitemap = await (await request.get("/sitemap.xml")).text();
  expect(sitemap.match(/<loc>/g)).toHaveLength(6);
  expect(await (await request.get("/robots.txt")).text()).toContain(
    "https://amuniva.com/sitemap.xml",
  );
  for (const asset of ["/amuniva.png", "/favicon.svg", "/apple-touch-icon.png"])
    expect((await request.get(asset)).status()).toBe(200);
  const html = await request.get("/");
  expect(html.headers()["cache-control"]).toBe("no-cache");
  const css = (await html.text()).match(/href="(\/assets\/[^"]+\.css)"/)[1];
  expect((await request.get(css)).headers()["cache-control"]).toContain(
    "immutable",
  );
  for (const route of ["/api/v1/ping", "/assets/missing.css"]) {
    const missing = await request.get(route);
    expect(missing.status()).toBe(404);
    expect(missing.headers()["cache-control"]).toBe("no-store");
  }
});
