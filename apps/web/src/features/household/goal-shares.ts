import { moneyStringToMinor } from "../../lib/money";
import type { HomeGoal } from "../../lib/queries/household-goals";
import type { HouseholdMember } from "../../lib/queries/household-members";
import type { DefaultSplitRule } from "../../lib/queries/shared-expenses";
import { allocateShares, memberOrder } from "../shared-expenses";

export const minor = (amount: string) => BigInt(moneyStringToMinor(amount));

export function contributionsByMember(goal: HomeGoal) {
  const people = new Map<
    string,
    {
      name: string;
      entries: HomeGoal["contributions"];
      total: bigint;
      held: bigint;
      free: bigint;
    }
  >();
  for (const entry of goal.contributions) {
    const person = people.get(entry.userId) ?? {
      name: entry.displayName,
      entries: [],
      total: 0n,
      held: 0n,
      free: 0n,
    };
    person.entries.push(entry);
    person.total += minor(entry.reserved) + minor(entry.used);
    person.held += minor(entry.committed);
    person.free += minor(entry.reserved) - minor(entry.committed);
    people.set(entry.userId, person);
  }
  return people;
}

// Mirrors split.Savings for display only. The request carries no client-computed shares.
export function previewGoalUse(
  goal: HomeGoal,
  members: HouseholdMember[],
  rule: DefaultSplitRule,
  amount: bigint,
) {
  const people = contributionsByMember(goal);
  const ordered = memberOrder(members);
  const payer = ordered.findIndex((m) => m.isSelf);
  const weights = ordered.map((m) => people.get(m.id)?.free ?? 0n);
  const available = weights.reduce((sum, value) => sum + value, 0n);
  if (
    amount <= 0n ||
    payer < 0 ||
    available <= 0n ||
    available !== minor(goal.spendable)
  )
    return null;
  const covered = amount > available ? available : amount;
  const shares = weights.map((weight) => (covered * weight) / available);
  let rest = covered - shares.reduce((sum, v) => sum + v, 0n);
  for (const i of [
    payer,
    ...ordered.map((_, i) => i).filter((i) => i !== payer),
  ]) {
    if (rest === 0n) break;
    if (weights[i]! > 0n) {
      shares[i]!++;
      rest--;
    }
  }
  const excess = amount - covered;
  if (excess > 0n) {
    const percent =
      rule.splitMethod === "PERCENT" &&
      rule.weights.length > 0 &&
      rule.weights.every((w) => ordered.some((m) => m.id === w.userId));
    const params = ordered.map((m) =>
      percent
        ? BigInt(rule.weights.find((w) => w.userId === m.id)?.basisPoints ?? 0)
        : 0n,
    );
    const extra = allocateShares(
      excess,
      percent ? "PERCENT" : "EQUAL",
      params,
      payer,
    );
    if (!extra) return null;
    extra.forEach((value, index) => {
      shares[index]! += value;
    });
  }
  return {
    excess,
    parts: ordered
      .map((member, index) => ({ member, amount: shares[index]! }))
      .filter((part) => part.amount > 0n),
  };
}
