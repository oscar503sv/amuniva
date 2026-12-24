import { expect, it, vi } from "vitest";
import { publicLocale, rememberPublicLocale } from "./public-locale";

it.each([
  ["?lang=en", "en"],
  ["?lang=es", "es"],
  ["?lang=fr", "es"],
  ["?lang=en-US", "es"],
  ["?lang=EN", "es"],
  ["?lang=en&lang=es", "es"],
  ["", "es"],
])("selects the initial public locale for %s", (search, expected) => {
  expect(publicLocale(search)).toBe(expected);
});

it("keeps only the link language in the tab until another link", () => {
  expect(publicLocale("?lang=en")).toBe("en");
  expect(publicLocale("")).toBe("en");
  expect(publicLocale("?lang=invalid")).toBe("en");
  expect(publicLocale("?lang=es")).toBe("es");
  expect(publicLocale("")).toBe("es");
  expect(localStorage.length).toBe(0);
});

it("honors a link without overwriting the manual device preference", () => {
  rememberPublicLocale("en");
  expect(publicLocale("?lang=es")).toBe("es");
  expect(publicLocale("?lang=es&lang=en")).toBe("en");
  sessionStorage.clear();
  expect(publicLocale("")).toBe("en");
  expect(Object.values(localStorage)).toEqual(["en"]);
  rememberPublicLocale("es");
  expect(publicLocale("?lang=en")).toBe("en");
  expect(publicLocale("")).toBe("es");
  expect(Object.values(localStorage)).toEqual(["es"]);
});

it("ignores invalid stored values", () => {
  localStorage.setItem("amuniva.public-locale", "EN");
  sessionStorage.setItem("amuniva.link-locale", "en-US");
  expect(publicLocale("")).toBe("es");
});

it("uses links and Spanish defaults when storage is blocked", () => {
  vi.stubGlobal("sessionStorage", undefined);
  vi.stubGlobal("localStorage", undefined);
  try {
    expect(publicLocale("?lang=en")).toBe("en");
    expect(() => rememberPublicLocale("en")).not.toThrow();
    expect(publicLocale("")).toBe("es");
  } finally {
    vi.unstubAllGlobals();
  }
});
