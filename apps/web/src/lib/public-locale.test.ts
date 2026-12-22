import { expect, it, vi } from "vitest";
import { publicLocale } from "./public-locale";

it.each([
  ["?lang=en", "es-SV", "en"],
  ["?lang=es", "en-US", "es"],
  ["?lang=fr", "en-US", "en"],
  ["?lang=en-US", "es", "es"],
  ["?lang=EN", "es", "es"],
  ["?lang=en&lang=es", "es", "es"],
  ["", "en-GB", "en"],
  ["", "fr", "es"],
])("selects the initial locale for %s on %s", (search, language, expected) => {
  expect(publicLocale(search, language)).toBe(expected);
});

it("keeps only the link language across reloads until another link", () => {
  expect(publicLocale("?lang=en", "es")).toBe("en");
  expect(publicLocale("", "es")).toBe("en");
  expect(publicLocale("?lang=invalid", "es")).toBe("en");
  expect(publicLocale("?lang=es", "en")).toBe("es");
  expect(publicLocale("", "en")).toBe("es");
});

it("uses links and browser defaults even without tab storage", () => {
  vi.stubGlobal("sessionStorage", undefined);
  try {
    expect(publicLocale("?lang=en", "es")).toBe("en");
    expect(publicLocale("", "es")).toBe("es");
  } finally {
    vi.unstubAllGlobals();
  }
});
