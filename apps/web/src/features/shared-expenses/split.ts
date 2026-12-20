// Preview of the server-side allocation (backend/internal/financialrules/split).
// Amounts are bigint minor units and weights are integer basis points, so no
// floating point ever touches money. The server remains authoritative.

export type SplitMethod = "EQUAL" | "PERCENT" | "AMOUNTS";

export const BASIS_POINTS = 10_000n;

/**
 * Splits `total` among participants in member order.
 * `parameters` are zero for EQUAL, basis points for PERCENT and minor units
 * for AMOUNTS. `payerIndex` is -1 when the payer does not participate.
 * Returns null when the inputs are not a valid allocation.
 */
export function allocateShares(
  total: bigint,
  method: SplitMethod,
  parameters: readonly bigint[],
  payerIndex: number,
): bigint[] | null {
  if (
    total <= 0n ||
    parameters.length === 0 ||
    payerIndex < -1 ||
    payerIndex >= parameters.length
  )
    return null;

  const shares: bigint[] = parameters.map(() => 0n);
  let remaining = 0n;
  switch (method) {
    case "EQUAL": {
      const count = BigInt(parameters.length);
      shares.fill(total / count);
      remaining = total % count;
      break;
    }
    case "PERCENT": {
      if (!sumMatches(parameters, BASIS_POINTS, 0n)) return null;
      remaining = total;
      parameters.forEach((weight, index) => {
        shares[index] = (total * weight) / BASIS_POINTS;
        remaining -= shares[index]!;
      });
      break;
    }
    case "AMOUNTS": {
      if (!sumMatches(parameters, total, 1n)) return null;
      parameters.forEach((amount, index) => {
        shares[index] = amount;
      });
      break;
    }
  }

  const eligible = (index: number) =>
    method !== "PERCENT" || parameters[index]! > 0n;
  if (remaining > 0n && payerIndex >= 0 && eligible(payerIndex)) {
    shares[payerIndex]!++;
    remaining--;
  }
  for (let index = 0; index < shares.length && remaining > 0n; index++) {
    if (index !== payerIndex && eligible(index)) {
      shares[index]!++;
      remaining--;
    }
  }
  return shares;
}

function sumMatches(
  parameters: readonly bigint[],
  target: bigint,
  minimum: bigint,
) {
  let rest = target;
  for (const parameter of parameters) {
    if (parameter < minimum || parameter > rest) return false;
    rest -= parameter;
  }
  return rest === 0n;
}

export function sumMinor(values: readonly bigint[]): bigint {
  return values.reduce((sum, value) => sum + value, 0n);
}

// "33.33" -> 3333n. Accepts up to two decimals and 0-100 %; comma or dot.
export function parsePercentToBasisPoints(input: string): bigint | null {
  const match = /^(\d{1,3})(?:[.,](\d{1,2}))?$/.exec(input.trim());
  if (!match) return null;
  const points =
    BigInt(match[1]!) * 100n + BigInt((match[2] ?? "").padEnd(2, "0"));
  return points <= BASIS_POINTS ? points : null;
}

export function basisPointsToPercent(points: bigint | number): string {
  const value = BigInt(points);
  const whole = value / 100n;
  const fraction = value % 100n;
  if (fraction === 0n) return whole.toString();
  const digits = fraction.toString().padStart(2, "0").replace(/0$/, "");
  return `${whole}.${digits}`;
}

// Canonical, lexicographically sortable UTC form of an RFC 3339 instant that
// keeps the full fractional precision (Date.parse would truncate to ms).
// Falls back to the original text when the format is unexpected.
export function normalizeInstant(value: string): string {
  const match =
    /^(\d{4})-(\d{2})-(\d{2})[Tt ](\d{2}):(\d{2}):(\d{2})(?:[.,](\d+))?(?:([Zz])|([+-])(\d{2}):?(\d{2}))$/.exec(
      value,
    );
  if (!match) return value;
  const [
    ,
    year,
    month,
    day,
    hour,
    minute,
    second,
    fraction = "",
    zulu,
    sign,
    offsetHour,
    offsetMinute,
  ] = match;
  const offset =
    zulu || sign === undefined
      ? 0
      : (sign === "-" ? -1 : 1) *
        (Number(offsetHour) * 60 + Number(offsetMinute));
  const seconds = new Date(
    Date.UTC(
      Number(year),
      Number(month) - 1,
      Number(day),
      Number(hour),
      Number(minute),
      Number(second),
    ) -
      offset * 60_000,
  )
    .toISOString()
    .slice(0, 19);
  return `${seconds}.${fraction.padEnd(9, "0").slice(0, 9)}`;
}

// Member order used by the server for remainder cents: join instant, then
// UUID (byte order of a UUID equals its lowercase hex text order).
export function memberOrder<T extends { id: string; joinedAt: string }>(
  members: readonly T[],
): T[] {
  const compare = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);
  return [...members].sort(
    (a, b) =>
      compare(normalizeInstant(a.joinedAt), normalizeInstant(b.joinedAt)) ||
      compare(a.id.toLowerCase(), b.id.toLowerCase()),
  );
}
