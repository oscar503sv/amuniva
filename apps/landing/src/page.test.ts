// @vitest-environment jsdom
import { expect, it } from "vitest";
import { en } from "../../web/src/legal/en";
import { es } from "../../web/src/legal/es";
import { legalVersion, legalContact } from "../../web/src/lib/legal";
import { pages, path, render, origin } from "./page";

for (const lang of ["es", "en"] as const) {
  for (const page of pages) {
    it(`renders static ${lang} /${page} with local assets and valid anchors`, () => {
      const doc = new DOMParser().parseFromString(
        render(lang, page, "/style.css"),
        "text/html",
      );
      expect(doc.documentElement.lang).toBe(lang);
      expect(doc.querySelector('link[rel="icon"]')?.getAttribute("href")).toBe(
        "/favicon.svg",
      );
      expect(
        doc
          .querySelector('link[rel="apple-touch-icon"][sizes="180x180"]')
          ?.getAttribute("href"),
      ).toBe("/apple-touch-icon.png");
      expect(
        doc.querySelector(
          "script,form,iframe,[style], [href*='app.amuniva.com']",
        ),
      ).toBeNull();
      expect(doc.querySelector("h1")?.textContent).toBeTruthy();
      const ids = Array.from(doc.querySelectorAll("[id]"), (e) => e.id);
      expect(new Set(ids).size).toBe(ids.length);
      for (const link of doc.querySelectorAll<HTMLAnchorElement>(
        "a[href^='#']",
      )) {
        expect(ids).toContain(link.hash.slice(1));
      }
      if (page === "404") return;
      for (const locale of ["es", "en"] as const) {
        expect(
          doc.querySelector(`[hreflang="${locale}"]`)?.getAttribute("href"),
        ).toBe(origin + path(locale, page));
      }
      expect(doc.querySelector("footer a")?.getAttribute("href")).toBe(
        "mailto:" + legalContact,
      );
      if (!page) {
        const action = new URL(
          doc.querySelector(".action")!.getAttribute("href")!,
        );
        expect(action.protocol + action.pathname).toBe(
          "mailto:" + legalContact,
        );
        // Mail clients do not decode "+" as a space.
        expect(action.search).not.toContain("+");
        expect(action.searchParams.get("subject")).toBe(
          lang === "es"
            ? "Invitación a la beta de Amuniva"
            : "Invitation to the Amuniva beta",
        );
        expect(action.searchParams.get("body")).toBeTruthy();
        expect(doc.querySelector(".fallback")?.textContent).toContain(
          legalContact,
        );
        const text = doc.body.textContent;
        for (const price of ["$0", "$6.99", "$59.99"])
          expect(text).toContain(price);
        expect(text).toContain(lang === "es" ? "Próximamente" : "Coming soon");
        return;
      }
      const source = { es, en }[lang];
      expect(doc.querySelector("time")?.textContent).toBe(legalVersion);
      const sections = Array.from(
        doc.querySelectorAll("article section"),
        (section) => [
          section.querySelector("h2")?.id,
          ...Array.from(
            section.querySelectorAll("h2, p:not(:has(a))"),
            (node) => node.textContent,
          ),
        ],
      );
      expect(sections).toEqual(source[page]);
      if (page === "privacy")
        expect(doc.querySelector("article a[rel]")?.textContent).toBe(
          source.source,
        );
    });
  }
}
