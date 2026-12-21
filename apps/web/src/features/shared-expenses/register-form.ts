import type { Message } from "../../lib/messages";
import type { HouseholdMember } from "../../lib/queries/household-members";
import type {
  DefaultSplitRule,
  SharedExpenseRegistration,
} from "../../lib/queries/shared-expenses";
import { parseAmountToMinor } from "../../lib/money";
import { validateEffectiveDate } from "../../lib/effective-date";
import {
  allocateShares,
  basisPointsToPercent,
  memberOrder,
  parsePercentToBasisPoints,
} from "./split";
import type { SplitMethod } from "./split";

// Shared expenses accept civil dates from 1900 (backend normalize()).
export const MIN_EXPENSE_DATE = "1900-01-01";

export type FormState = {
  description: string;
  amount: string;
  date: string;
  payerId: string;
  method: SplitMethod;
  selected: readonly string[];
  // PERCENT: percentage text per member. AMOUNTS: decimal amount text.
  values: Readonly<Record<string, string>>;
  accountId: string;
  categoryId: string;
};

export type FormErrors = {
  description?: Message;
  amount?: Message;
  date?: Message;
  payer?: Message;
  participants?: Message;
  split?: Message;
  account?: Message;
  category?: Message;
  values: Record<string, Message>;
};

export type Evaluation = {
  errors: FormErrors;
  valid: boolean;
  total: bigint | null;
  // Share per selected member, when the split can be computed.
  shares: ReadonlyMap<string, bigint> | null;
  // Sum of entered percentages (basis points) or amounts (minor units).
  enteredSum: bigint | null;
  needsFunding: boolean;
  needsCategory: boolean;
  body: SharedExpenseRegistration | null;
};

export function initialFormState({
  rule,
  members,
  selfId,
  today,
}: {
  rule: DefaultSplitRule | undefined;
  members: readonly HouseholdMember[];
  selfId: string;
  today: string;
}): FormState {
  const ids = memberOrder(members).map(({ id }) => id);
  const base = {
    description: "",
    amount: "",
    date: today,
    payerId: selfId,
    accountId: "",
    categoryId: "",
  };
  if (rule?.splitMethod === "PERCENT") {
    const weights = new Map(
      rule.weights.map(({ userId, basisPoints }) => [userId, basisPoints]),
    );
    const selected = ids.filter((id) => weights.has(id));
    if (selected.length > 0) {
      return {
        ...base,
        method: "PERCENT",
        selected,
        values: Object.fromEntries(
          selected.map((id) => [
            id,
            basisPointsToPercent(weights.get(id) ?? 0),
          ]),
        ),
      };
    }
  }
  return { ...base, method: "EQUAL", selected: ids, values: {} };
}

export function evaluateForm(
  state: FormState,
  {
    selfId,
    members,
    today,
  }: { selfId: string; members: readonly HouseholdMember[]; today: string },
): Evaluation {
  const errors: FormErrors = { values: {} };
  const ordered = memberOrder(members).map(({ id }) => id);
  const participants = ordered.filter((id) => state.selected.includes(id));

  const description = state.description.trim();
  if (!description || [...description].length > 500)
    errors.description = "sharedErrDescription";

  const parsedAmount = parseAmountToMinor(state.amount.trim());
  const total = parsedAmount.ok ? parsedAmount.minor : null;
  if (!parsedAmount.ok) errors.amount = "sharedErrAmount";

  const dateProblem = validateEffectiveDate(
    state.date,
    today,
    MIN_EXPENSE_DATE,
  );
  if (dateProblem === "future") errors.date = "sharedErrDateFuture";
  else if (dateProblem) errors.date = "sharedErrDateInvalid";

  if (!ordered.includes(state.payerId)) errors.payer = "sharedErrPayer";

  const split = evaluateSplit(state, participants, total);
  const { shares, enteredSum } = split;
  Object.assign(errors, split.errors);

  const needsFunding = state.payerId === selfId;
  const ownShare = shares?.get(selfId) ?? 0n;
  const needsCategory = needsFunding && ownShare > 0n;
  if (needsFunding && !state.accountId) errors.account = "sharedErrAccount";
  if (needsCategory && !state.categoryId) errors.category = "sharedErrCategory";

  const valid =
    !errors.description &&
    !errors.amount &&
    !errors.date &&
    !errors.payer &&
    !errors.participants &&
    !errors.split &&
    !errors.account &&
    !errors.category &&
    Object.keys(errors.values).length === 0 &&
    total !== null &&
    shares !== null;

  let body: SharedExpenseRegistration | null = null;
  if (valid) {
    body = {
      payerId: state.payerId,
      description,
      expenseDate: state.date,
      totalMinor: total.toString(),
      splitMethod: state.method,
      members: split.members,
      // The payer always pays from one of their own accounts.
      ...(needsFunding && {
        accountId: state.accountId,
        ...(needsCategory && { categoryId: state.categoryId }),
      }),
    };
  }
  return {
    errors,
    valid,
    total,
    shares,
    enteredSum,
    needsFunding,
    needsCategory,
    body,
  };
}

export function evaluateSplit(
  state: Pick<FormState, "method" | "payerId" | "values">,
  participants: readonly string[],
  total: bigint | null,
) {
  const errors: Pick<FormErrors, "values" | "participants" | "split"> = {
    values: {},
  };
  if (participants.length === 0) errors.participants = "sharedErrParticipants";
  // Per-member parameters for the chosen method.
  const parameters: bigint[] = [];
  let enteredSum: bigint | null = null;
  if (state.method === "PERCENT") {
    let sum = 0n;
    for (const id of participants) {
      const points = parsePercentToBasisPoints(state.values[id] ?? "");
      if (points === null) errors.values[id] = "sharedErrPercentFormat";
      else sum += points;
      parameters.push(points ?? 0n);
    }
    enteredSum = sum;
    if (
      participants.length > 0 &&
      Object.keys(errors.values).length === 0 &&
      sum !== 10_000n
    )
      errors.split = "sharedErrPercentSum";
  } else if (state.method === "AMOUNTS") {
    let sum = 0n;
    for (const id of participants) {
      const parsed = parseAmountToMinor(state.values[id]?.trim() ?? "");
      if (!parsed.ok) {
        errors.values[id] =
          parsed.reason === "zero"
            ? "sharedErrAmountsPositive"
            : "sharedErrAmount";
        parameters.push(0n);
      } else {
        sum += parsed.minor;
        parameters.push(parsed.minor);
      }
    }
    enteredSum = sum;
    if (
      total !== null &&
      participants.length > 0 &&
      Object.keys(errors.values).length === 0 &&
      sum !== total
    )
      errors.split = "sharedErrAmountsSum";
  } else {
    participants.forEach(() => parameters.push(0n));
  }

  const computed =
    total !== null && participants.length > 0
      ? allocateShares(
          total,
          state.method,
          parameters,
          participants.indexOf(state.payerId),
        )
      : null;
  const shares =
    computed && Object.keys(errors.values).length === 0
      ? new Map(participants.map((id, index) => [id, computed[index]!]))
      : null;

  const members = participants.map((userId, index) => {
    if (state.method === "PERCENT")
      return { userId, basisPoints: Number(parameters[index]) };
    if (state.method === "AMOUNTS")
      return { userId, amountMinor: parameters[index]!.toString() };
    return { userId };
  });
  return { errors, shares, enteredSum, members };
}
