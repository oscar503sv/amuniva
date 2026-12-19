import { describe, expect, it } from "vitest";
import {
  addMonthsClampedDate,
  buildInstallmentPreview,
  nextCardInstallmentDate,
  normalizeRateE4,
  parseInstallmentCount,
  parseRateE4,
  suggestedInstallment,
} from "./installment";

describe("installment calculations", () => {
  it("parses counts and rates", () => {
    expect(parseInstallmentCount("2")).toBe(2);
    expect(parseInstallmentCount("60")).toBe(60);
    for (const raw of ["", "1", "61", "2.5", "x"]) {
      expect(parseInstallmentCount(raw)).toBeUndefined();
    }
    expect(parseRateE4("12.7500")).toEqual({ ok: true, value: 127_500n });
    expect(parseRateE4("0")).toEqual({ ok: true, value: 0n });
    expect(parseRateE4("")).toEqual({ ok: true, value: null });
    for (const raw of ["-1", "1.00001", "1000", "abc"]) {
      expect(parseRateE4(raw).ok).toBe(false);
    }
    expect(normalizeRateE4(127_500n)).toBe("12.75");
    expect(normalizeRateE4(50_000n)).toBe("5");
  });

  it("matches zero-rate floor and exact last installment", () => {
    expect(suggestedInstallment(10_000n, null, 3)).toBe(3_333n);
    expect(suggestedInstallment(10_000n, 0n, 3)).toBe(3_333n);
    const preview = buildInstallmentPreview({
      totalMinor: 10_000n,
      count: 3,
      rateE4: null,
      installmentMinor: null,
      firstDate: "2026-12-20",
    });
    expect(preview?.rows.map((row) => row.amount)).toEqual([
      3_333n,
      3_333n,
      3_334n,
    ]);
    expect(preview?.rows.reduce((total, row) => total + row.amount, 0n)).toBe(
      10_000n,
    );
    expect(preview?.rows.map((row) => row.date)).toEqual([
      "2026-12-20",
      "2027-01-20",
      "2027-02-20",
    ]);
    expect(
      buildInstallmentPreview({
        totalMinor: 10_000n,
        count: 3,
        rateE4: null,
        installmentMinor: 5_000n,
        firstDate: "2026-12-20",
      }),
    ).toBeUndefined();
  });

  it("computes the informational French installment", () => {
    expect(suggestedInstallment(100_000n, 120_000n, 12)).toBe(8_885n);
  });

  it("clamps dates and resolves the default card due date", () => {
    expect(addMonthsClampedDate("2026-01-31", 1)).toBe("2026-02-28");
    expect(addMonthsClampedDate("2028-01-31", 1)).toBe("2028-02-29");
    expect(addMonthsClampedDate("2026-01-31", 2)).toBe("2026-03-31");
    expect(nextCardInstallmentDate("2026-12-17", 20)).toBe("2026-12-20");
    expect(nextCardInstallmentDate("2026-12-21", 20)).toBe("2027-01-20");
    expect(nextCardInstallmentDate("2026-12-17", null)).toBe("2027-01-17");
  });
});
