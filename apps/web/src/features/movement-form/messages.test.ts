import { describe, expect, it } from "vitest";
import { messages } from "../../lib/messages";
import { movementFormMessages } from "../../lib/catalogs/movement-form";

describe("movement form i18n", () => {
  it("has the same keys in Spanish and English", () => {
    const esKeys = Object.keys(movementFormMessages.es).sort();
    const enKeys = Object.keys(movementFormMessages.en).sort();
    expect(enKeys).toEqual(esKeys);
    expect(esKeys.length).toBeGreaterThan(30);
  });

  it("registers every movement key in the central dictionary for both locales", () => {
    expect(Object.keys(messages.en).sort()).toEqual(
      Object.keys(messages.es).sort(),
    );
    for (const key of Object.keys(movementFormMessages.es)) {
      expect(messages.es).toHaveProperty(key);
      expect(messages.en).toHaveProperty(key);
    }
  });

  it("does not leave empty translations", () => {
    for (const locale of ["es", "en"] as const) {
      for (const [key, value] of Object.entries(movementFormMessages[locale])) {
        expect(value.trim(), `${locale}.${key}`).not.toBe("");
      }
    }
  });
});
