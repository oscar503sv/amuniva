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
  test(`${lang} keyboard order and text reflow`, async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 800 });
    await page.goto(lang === "es" ? "/" : "/en/");
    await page.evaluate(() => document.fonts.ready);
    const links = await page.locator("header a").evaluateAll((anchors) =>
      anchors
        .map((a) => {
          const { top, left } = a.getBoundingClientRect();
          return { top, left, href: a.getAttribute("href") };
        })
        .sort((a, b) => a.top - b.top || a.left - b.left),
    );
    await page.keyboard.press("Tab");
    await expect(page.locator(".skip")).toBeFocused();
    for (const { href } of links) {
      await page.keyboard.press("Tab");
      await expect(page.locator(`header a[href="${href}"]`)).toBeFocused();
    }
    for (const width of [320, 1024]) {
      await page.setViewportSize({ width, height: 800 });
      if (width === 1024) {
        // Increase text only. The viewport and device scale stay unchanged.
        await page.evaluate(() =>
          document.styleSheets[0].insertRule(":root { font-size: 200% }"),
        );
        await expect(page.locator("body")).toHaveCSS("font-size", "32px");
      }
      expect(
        await page.evaluate(() => document.documentElement.scrollWidth),
      ).toBe(width);
      for (const selector of ["#features", "#plans", ".comparison"]) {
        const columns = await page
          .locator(selector)
          .evaluate((el) => getComputedStyle(el).gridTemplateColumns);
        expect(columns.split(" ")).toHaveLength(1);
      }
      // A word crossing a line has multiple rectangles, even inside a clipped panel.
      const split = await page.evaluate(() => {
        const words = [];
        const walker = document.createTreeWalker(
          document.body,
          NodeFilter.SHOW_TEXT,
        );
        const range = document.createRange();
        while (walker.nextNode()) {
          const node = walker.currentNode;
          for (const match of node.textContent.matchAll(/\p{L}+/gu)) {
            range.setStart(node, match.index);
            range.setEnd(node, match.index + match[0].length);
            if (range.getClientRects().length > 1) words.push(match[0]);
          }
        }
        return words;
      });
      expect(split).toEqual([]);
    }
  });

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
        const plans = page.locator("#plans");
        await expect(plans).toContainText(
          lang === "es"
            ? "1 evento o proyecto personal y 1 del hogar"
            : "1 personal and 1 household event or project",
        );
        await expect(plans).toContainText(
          lang === "es"
            ? "Eventos y proyectos ilimitados"
            : "Unlimited events and projects",
        );
        const dir = process.env.AMUNIVA_EVENT_SCREENSHOTS;
        if (dir)
          for (const width of [1440, 360]) {
            await page.setViewportSize({ width, height: 1400 });
            await plans.screenshot({
              path: dir + "/planes-" + lang + "-" + width + ".png",
            });
          }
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
            /^(mailto:support@amuniva\.com(\?subject=[^&+]+&body=[^&+]+)?|https:\/\/www\.jurisprudencia\.gob\.sv\/.*)$/,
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
  const method = await request.post("/");
  expect(method.status()).toBe(405);
  expect(await method.text()).toBe("405 Method Not Allowed");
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
