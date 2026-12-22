import { expect, it } from "vitest";
import type { HomeGoal } from "../../lib/queries/household-goals";
import type { HouseholdMember } from "../../lib/queries/household-members";
import type { DefaultSplitRule } from "../../lib/queries/shared-expenses";
import { contributionsByMember, previewGoalUse } from "./goal-shares";

const members: HouseholdMember[] = ["a", "b", "c"].map((id) => ({
  id,
  displayName: id,
  isSelf: id === "b",
  role: "MEMBER",
  joinedAt: "2026-10-10T00:00:00Z",
}));
const equal: DefaultSplitRule = { splitMethod: "EQUAL", weights: [] };
const percent: DefaultSplitRule = {
  splitMethod: "PERCENT",
  weights: [
    { userId: "a", basisPoints: 2500 },
    { userId: "c", basisPoints: 7500 },
  ],
};
function entry(
  userId: string,
  reserved: string,
  committed = "0.00",
  used = "0.00",
) {
  return {
    userId,
    displayName: userId,
    accountDeleted: false,
    deposits: 1,
    reserved,
    committed,
    used,
  };
}
const goal: HomeGoal = {
  id: "trip",
  name: "Trip",
  target: "1000.00",
  status: "ACTIVE",
  canEdit: false,
  targetDate: null,
  progress: "1000.00",
  reserved: "1000.00",
  committed: "0.00",
  spendable: "1000.00",
  used: "0.00",
  contributions: [
    entry("b", "400.00"),
    { ...entry("a", "600.00"), deposits: 2 },
  ],
};
function shares(total: bigint, rule = equal) {
  return previewGoalUse(goal, members, rule, total)?.parts.map((p) => [
    p.member.id,
    p.amount,
  ]);
}
it("uses totals across all deposit pages and gives the first remainder cent to the payer", () => {
  expect(contributionsByMember(goal).get("a")?.deposits).toBe(2);
  expect(contributionsByMember(goal).get("a")?.total).toBe(60000n);
  expect(shares(100000n)).toEqual([
    ["a", 60000n],
    ["b", 40000n],
  ]);
  expect(shares(101n)).toEqual([
    ["a", 60n],
    ["b", 41n],
  ]);
  expect(shares(1n)).toEqual([["b", 1n]]);
});
it("uses the household rule only for the excess", () => {
  expect(shares(100004n)).toEqual([
    ["a", 60001n],
    ["b", 40002n],
    ["c", 1n],
  ]);
  expect(shares(100004n, percent)).toEqual([
    ["a", 60001n],
    ["b", 40000n],
    ["c", 3n],
  ]);
});
it("excludes held and spent funds and keeps the payer out of a fully covered share with no weight", () => {
  const pending = {
    ...goal,
    spendable: "350.00",
    committed: "400.00",
    reserved: "750.00",
    used: "250.00",
    contributions: [
      entry("b", "400.00", "400.00"),
      entry("a", "350.00", "0.00", "250.00"),
    ],
  };
  expect(contributionsByMember(pending).get("a")?.total).toBe(60000n);
  expect(previewGoalUse(pending, members, equal, 100n)?.parts).toEqual([
    { member: members[0], amount: 100n },
  ]);
});
it("rejects inconsistent totals or missing payer and falls back to equal for an inactive percentage member", () => {
  expect(
    previewGoalUse({ ...goal, spendable: "1.00" }, members, equal, 1n),
  ).toBeNull();
  expect(
    previewGoalUse(
      goal,
      members.filter((m) => !m.isSelf),
      equal,
      1n,
    ),
  ).toBeNull();
  expect(
    previewGoalUse(goal, members.slice(0, 2), percent, 100004n)?.parts.map(
      (p) => p.amount,
    ),
  ).toEqual([60002n, 40002n]);
});
