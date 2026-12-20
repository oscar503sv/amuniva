import { describe, expect, it } from "vitest";
import {
  allocateShares,
  basisPointsToPercent,
  memberOrder,
  normalizeInstant,
  parsePercentToBasisPoints,
  sumMinor,
} from "./split";

const zeros = (count: number) => Array.from({ length: count }, () => 0n);

describe("allocateShares", () => {
  it.each([
    ["equal with payer first", 101n, "EQUAL", zeros(3), 2, [34n, 33n, 34n]],
    ["equal without payer", 101n, "EQUAL", zeros(3), -1, [34n, 34n, 33n]],
    [
      "percent with payer first",
      101n,
      "PERCENT",
      [5000n, 3000n, 2000n],
      2,
      [50n, 30n, 21n],
    ],
    [
      "zero-weight payer gets no remainder",
      101n,
      "PERCENT",
      [5000n, 0n, 5000n],
      1,
      [51n, 0n, 50n],
    ],
    [
      "zero weights skipped before remainder recipients",
      5n,
      "PERCENT",
      [0n, 2500n, 2500n, 5000n],
      -1,
      [0n, 2n, 1n, 2n],
    ],
    ["amounts", 101n, "AMOUNTS", [10n, 90n, 1n], 2, [10n, 90n, 1n]],
    ["one cent", 1n, "EQUAL", zeros(2), 1, [0n, 1n]],
  ] as const)("%s", (_name, total, method, parameters, payer, expected) => {
    expect(allocateShares(total, method, parameters, payer)).toEqual(expected);
  });

  it.each([
    ["underallocated percent", 100n, "PERCENT", [9999n]],
    ["amounts that do not add up", 100n, "AMOUNTS", [60n, 30n]],
    ["zero explicit amount", 100n, "AMOUNTS", [100n, 0n]],
    ["empty", 100n, "EQUAL", []],
    ["non-positive total", 0n, "EQUAL", [0n]],
  ] as const)("rejects %s", (_name, total, method, parameters) => {
    expect(allocateShares(total, method, parameters, -1)).toBeNull();
  });

  it("always conserves the total for the largest posting amount", () => {
    const total = 99_999_999_999_999n;
    for (const members of [1, 2, 3, 5, 6]) {
      const shares = allocateShares(total, "EQUAL", zeros(members), 0);
      expect(sumMinor(shares!)).toBe(total);
    }
  });

  it("rejects an invalid payer index", () => {
    expect(allocateShares(100n, "EQUAL", zeros(1), 1)).toBeNull();
  });
});

describe("percent helpers", () => {
  it.each([
    ["50", 5000n],
    ["33.33", 3333n],
    ["33,3", 3330n],
    ["100", 10000n],
    ["0", 0n],
  ])("parses %s", (input, expected) => {
    expect(parsePercentToBasisPoints(input)).toBe(expected);
  });

  it.each(["", "abc", "100.01", "101", "1.234", "-5", "1e2"])(
    "rejects %s",
    (input) => {
      expect(parsePercentToBasisPoints(input)).toBeNull();
    },
  );

  it("formats basis points", () => {
    expect(basisPointsToPercent(3333)).toBe("33.33");
    expect(basisPointsToPercent(5000n)).toBe("50");
    expect(basisPointsToPercent(3330)).toBe("33.3");
  });
});

it("orders members by join date then id", () => {
  const ordered = memberOrder([
    { id: "b", joinedAt: "2026-12-02T00:00:00Z" },
    { id: "c", joinedAt: "2026-12-01T00:00:00Z" },
    { id: "a", joinedAt: "2026-12-02T00:00:00Z" },
  ]);
  expect(ordered.map(({ id }) => id)).toEqual(["c", "a", "b"]);
});

// Golden values produced by the server's split.Allocate (backend/internal/
// financialrules/split) for the same inputs, so the preview cannot drift.
describe("allocateShares against server results", () => {
  const big = 99_999_999_999_999n;
  const zeros = (count: number) => Array.from({ length: count }, () => 0n);
  it.each([
    ["equal, payer excluded", 7n, "EQUAL", zeros(3), -1, [3n, 2n, 2n]],
    [
      "equal, large total, payer last of six",
      big,
      "EQUAL",
      zeros(6),
      5,
      [
        16666666666667n,
        16666666666667n,
        16666666666666n,
        16666666666666n,
        16666666666666n,
        16666666666667n,
      ],
    ],
    [
      "equal, large total, payer excluded",
      big,
      "EQUAL",
      zeros(4),
      -1,
      [25000000000000n, 25000000000000n, 25000000000000n, 24999999999999n],
    ],
    [
      "percent, payer excluded",
      1001n,
      "PERCENT",
      [3333n, 3333n, 3334n],
      -1,
      [334n, 334n, 333n],
    ],
    [
      "percent, zero-weight payer",
      1001n,
      "PERCENT",
      [4000n, 0n, 6000n],
      1,
      [401n, 0n, 600n],
    ],
    [
      "percent, leading 0 % participant, payer excluded",
      7n,
      "PERCENT",
      [0n, 3333n, 3333n, 3334n],
      -1,
      [0n, 3n, 2n, 2n],
    ],
    [
      "percent, large total",
      big,
      "PERCENT",
      [3333n, 3333n, 3334n],
      0,
      [33330000000000n, 33330000000000n, 33339999999999n],
    ],
    [
      "percent, large total, 0 % payer",
      big,
      "PERCENT",
      [0n, 3333n, 3333n, 3334n],
      0,
      [0n, 33330000000000n, 33330000000000n, 33339999999999n],
    ],
    [
      "amounts, large total",
      big,
      "AMOUNTS",
      [big - 2n, 1n, 1n],
      1,
      [99999999999997n, 1n, 1n],
    ],
    ["amounts, payer excluded", 100n, "AMOUNTS", [30n, 70n], -1, [30n, 70n]],
  ] as const)("%s", (_name, total, method, parameters, payer, expected) => {
    const shares = allocateShares(total, method, parameters, payer);
    expect(shares).toEqual(expected);
    expect(sumMinor(shares!)).toBe(total);
  });
});

describe("member order", () => {
  it("keeps sub-millisecond precision when joined instants collide in ms", () => {
    const ordered = memberOrder([
      { id: "a", joinedAt: "2026-12-01T10:00:00.123456Z" },
      { id: "b", joinedAt: "2026-12-01T10:00:00.123455Z" },
      { id: "c", joinedAt: "2026-12-01T10:00:00.1234Z" },
    ]);
    expect(ordered.map(({ id }) => id)).toEqual(["c", "b", "a"]);
  });

  it("compares offsets by instant and breaks ties by lowercase id", () => {
    const ordered = memberOrder([
      { id: "B", joinedAt: "2026-12-01T05:00:00-05:00" },
      { id: "a", joinedAt: "2026-12-01T10:00:00Z" },
      { id: "z", joinedAt: "2026-12-01T09:59:59Z" },
    ]);
    expect(ordered.map(({ id }) => id)).toEqual(["z", "a", "B"]);
  });

  it("normalizes instants to a sortable UTC form", () => {
    expect(normalizeInstant("2026-12-01T05:00:00.5-05:00")).toBe(
      "2026-12-01T10:00:00.500000000",
    );
    expect(normalizeInstant("not a date")).toBe("not a date");
  });
});
