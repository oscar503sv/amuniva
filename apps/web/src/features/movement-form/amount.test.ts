import { describe, expect, it } from "vitest";
import {
  MAX_MINOR_UNITS,
  formatMinorToDecimal,
  moneyStringToMinor,
  parseAmountToMinor,
} from "../../lib/money";
import {
  todayInTimeZone,
  validateEffectiveDate,
} from "../../lib/effective-date";
import { buildMovementPayload } from "./payload";

describe("parseAmountToMinor", () => {
  it.each([
    ["45", "45.00", 4500n],
    ["45,123", "45123.00", 4512300n],
    ["123.456", "123456.00", 12345600n],
    ["0.5", "0.50", 50n],
    ["0,50", "0.50", 50n],
    ["1234.56", "1234.56", 123456n],
    ["1234,56", "1234.56", 123456n],
    ["1.234,56", "1234.56", 123456n],
    ["1,234.56", "1234.56", 123456n],
    ["1.234", "1234.00", 123400n],
    ["1,234", "1234.00", 123400n],
    ["1,5", "1.50", 150n],
    ["12.345.678,90", "12345678.90", 1234567890n],
    ["12,345,678.9", "12345678.90", 1234567890n],
    ["1.000.000.000.000,00", "1000000000000.00", MAX_MINOR_UNITS],
    ["45,5", "45.50", 4550n],
    ["45.56", "45.56", 4556n],
    [".5", "0.50", 50n],
    [",01", "0.01", 1n],
    ["0,01", "0.01", 1n],
    ["007,10", "7.10", 710n],
    ["1000000000000.00", "1000000000000.00", MAX_MINOR_UNITS],
  ])("parses %s to %s", (input, canonical, minor) => {
    expect(parseAmountToMinor(input)).toEqual({ ok: true, minor, canonical });
  });

  it.each([
    ["", "empty"],
    ["0", "zero"],
    ["0,00", "zero"],
    ["0.000", "format"],
    ["0.001", "format"],
    ["0.010", "format"],
    ["0,001", "format"],
    ["00.001", "format"],
    ["01,234.56", "format"],
    ["+45", "format"],
    ["-45", "format"],
    ["1e3", "format"],
    ["1.23.4", "format"],
    ["1,23,456.7", "format"],
    ["1.234.5", "format"],
    ["12,34,567", "format"],
    ["1.234.567,8.9", "format"],
    ["1.234,567", "format"],
    ["1234.567", "format"],
    ["1.2345", "format"],
    ["1,2345", "format"],
    ["1 234,56", "format"],
    ["1\u00a0234,56", "format"],
    ["45\n", "format"],
    ["45.", "format"],
    [",", "format"],
    [" 45", "format"],
    ["45 ", "format"],
    ["abc", "format"],
    ["12,34,56", "format"],
    ["45.00.01", "format"],
    ["1000000000000.01", "tooLarge"],
    ["999999999999999999999", "tooLarge"],
    ["9,223,372,036,854,775,808.01", "tooLarge"],
  ])("rejects %j as %s", (input, reason) => {
    expect(parseAmountToMinor(input)).toEqual({ ok: false, reason });
  });
  it("round-trips the canonical amount at the limit", () => {
    const parsed = parseAmountToMinor("1.000.000.000.000,00");
    expect(parsed.ok).toBe(true);
    if (!parsed.ok) return;
    expect(parsed.minor).toBe(MAX_MINOR_UNITS);
    expect(parseAmountToMinor(parsed.canonical)).toEqual(parsed);
  });
});

describe("moneyStringToMinor", () => {
  it.each([
    ["45.00", "4500"],
    ["-12.50", "-1250"],
    ["0.05", "5"],
    ["-0.00", "0"],
    ["1000000000000.00", "100000000000000"],
  ])("converts %s to %s minor units", (input, expected) => {
    expect(moneyStringToMinor(input)).toBe(expected);
  });
});

describe("effective dates", () => {
  it("computes today in the profile time zone", () => {
    const instant = new Date("2026-12-17T01:00:00Z");
    expect(todayInTimeZone("America/El_Salvador", instant)).toBe("2026-12-16");
    expect(todayInTimeZone("UTC", instant)).toBe("2026-12-17");
  });

  it.each([
    ["", "empty"],
    ["2026-02-30", "invalid"],
    ["2026/01/02", "invalid"],
    ["not-a-date", "invalid"],
    ["1969-12-31", "tooOld"],
    ["2026-12-18", "future"],
  ])("rejects %j as %s", (value, error) => {
    expect(validateEffectiveDate(value, "2026-12-17")).toBe(error);
  });

  it("accepts today and past civil dates", () => {
    expect(validateEffectiveDate("2026-12-17", "2026-12-17")).toBeNull();
    expect(validateEffectiveDate("1970-01-01", "2026-12-17")).toBeNull();
    expect(validateEffectiveDate("2024-02-29", "2026-12-17")).toBeNull();
  });
});

describe("buildMovementPayload", () => {
  const base = {
    type: "EXPENSE" as const,
    accountId: "acc-1",
    counterAccountId: "",
    categoryId: "cat-1",
    amount: "45,5",
    effectiveDate: "2026-12-17",
    description: "  Supermercado  ",
  };

  it("omits counterAccountId and optional fields that are empty", () => {
    expect(
      buildMovementPayload(
        { ...base, categoryId: "", description: "   " },
        formatMinorToDecimal(4550n),
      ),
    ).toEqual({
      type: "EXPENSE",
      accountId: "acc-1",
      amount: "45.50",
      effectiveDate: "2026-12-17",
    });
  });

  it("builds transfer payloads without categoryId", () => {
    expect(
      buildMovementPayload(
        {
          ...base,
          type: "TRANSFER",
          counterAccountId: "acc-2",
          description: "",
        },
        formatMinorToDecimal(1000n),
      ),
    ).toEqual({
      type: "TRANSFER",
      accountId: "acc-1",
      counterAccountId: "acc-2",
      amount: "10.00",
      effectiveDate: "2026-12-17",
    });
  });

  it("builds card payment payloads without categoryId", () => {
    expect(
      buildMovementPayload(
        {
          ...base,
          type: "CARD_PAYMENT",
          counterAccountId: "card-1",
          categoryId: "ignored",
          description: "Pago",
        },
        formatMinorToDecimal(8000n),
      ),
    ).toEqual({
      type: "CARD_PAYMENT",
      accountId: "acc-1",
      counterAccountId: "card-1",
      amount: "80.00",
      effectiveDate: "2026-12-17",
      description: "Pago",
    });
  });

  it("builds income payloads with categoryId", () => {
    expect(
      buildMovementPayload(
        { ...base, type: "INCOME", counterAccountId: "ignored" },
        formatMinorToDecimal(120000n),
      ),
    ).toEqual({
      type: "INCOME",
      accountId: "acc-1",
      categoryId: "cat-1",
      amount: "1200.00",
      effectiveDate: "2026-12-17",
      description: "Supermercado",
    });
  });
});
