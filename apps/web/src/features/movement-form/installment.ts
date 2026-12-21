import { formatMinorToDecimal } from "../../lib/money";
import {
  civilDate,
  isCivilDate,
  parseCivilDate,
} from "../../lib/obligation-dates";

export const MIN_INSTALLMENT_COUNT = 2;
export const MAX_INSTALLMENT_COUNT = 60;
const MAX_RATE_E4 = 9_999_999n;
const MONTHLY_RATE_DENOMINATOR = 12_000_000n;

export type InstallmentPreviewRow = {
  number: number;
  date: string;
  amount: bigint;
};

export type InstallmentPreview = {
  installment: bigint;
  rows: InstallmentPreviewRow[];
};

export function parseInstallmentCount(raw: string): number | undefined {
  if (!/^\d+$/.test(raw)) return undefined;
  const value = Number(raw);
  if (
    !Number.isSafeInteger(value) ||
    value < MIN_INSTALLMENT_COUNT ||
    value > MAX_INSTALLMENT_COUNT
  ) {
    return undefined;
  }
  return value;
}

export function parseRateE4(
  raw: string,
): { ok: true; value: bigint | null } | { ok: false } {
  const trimmed = raw.trim();
  if (trimmed === "") return { ok: true, value: null };
  if (!/^[0-9]+(?:\.[0-9]{1,4})?$/.test(trimmed)) return { ok: false };
  const [whole = "0", fraction = ""] = trimmed.split(".");
  if (whole.length > 6) return { ok: false };
  const scaled =
    BigInt(whole) * 10_000n + BigInt((fraction + "0000").slice(0, 4));
  if (scaled > MAX_RATE_E4) return { ok: false };
  return { ok: true, value: scaled };
}

export function normalizeRateE4(value: bigint): string {
  const whole = value / 10_000n;
  const fraction = value % 10_000n;
  if (fraction === 0n) return whole.toString();
  const digits = fraction.toString().padStart(4, "0").replace(/0+$/, "");
  return `${whole.toString()}.${digits}`;
}

function roundHalfUp(numerator: bigint, denominator: bigint): bigint {
  const quotient = numerator / denominator;
  const remainder = numerator % denominator;
  return remainder * 2n >= denominator ? quotient + 1n : quotient;
}

function frenchInstallment(
  total: bigint,
  rateE4: bigint,
  count: number,
): bigint {
  const scale = MONTHLY_RATE_DENOMINATOR;
  const plus = scale + rateE4;
  const power = BigInt(count);
  const plusPow = plus ** power;
  const scalePow = scale ** power;
  return roundHalfUp(total * rateE4 * plusPow, scale * (plusPow - scalePow));
}

export function suggestedInstallment(
  totalMinor: bigint,
  rateE4: bigint | null,
  count: number,
): bigint | undefined {
  if (
    totalMinor <= 0n ||
    !Number.isSafeInteger(count) ||
    count < MIN_INSTALLMENT_COUNT ||
    count > MAX_INSTALLMENT_COUNT
  ) {
    return undefined;
  }
  if (rateE4 === null || rateE4 === 0n) {
    const value = totalMinor / BigInt(count);
    return value > 0n ? value : undefined;
  }
  if (rateE4 < 0n || rateE4 > MAX_RATE_E4) return undefined;
  const value = frenchInstallment(totalMinor, rateE4, count);
  return value > 0n ? value : undefined;
}

function monthDate(year: number, monthIndex: number, day: number): string {
  const first = new Date(Date.UTC(year, monthIndex, 1));
  const lastDay = new Date(
    Date.UTC(first.getUTCFullYear(), first.getUTCMonth() + 1, 0),
  ).getUTCDate();
  return civilDate(
    new Date(
      Date.UTC(
        first.getUTCFullYear(),
        first.getUTCMonth(),
        Math.min(Math.max(day, 1), lastDay),
      ),
    ),
  );
}

export function addMonthsClampedDate(value: string, months: number): string {
  const anchor = parseCivilDate(value);
  if (!anchor) return value;
  return monthDate(
    anchor.getUTCFullYear(),
    anchor.getUTCMonth() + months,
    anchor.getUTCDate(),
  );
}

export function nextCardInstallmentDate(
  today: string,
  dueDay: number | null | undefined,
): string {
  if (dueDay === null || dueDay === undefined) {
    return addMonthsClampedDate(today, 1);
  }
  const anchor = parseCivilDate(today);
  if (!anchor) return today;
  const current = monthDate(
    anchor.getUTCFullYear(),
    anchor.getUTCMonth(),
    dueDay,
  );
  if (current >= today) return current;
  return monthDate(anchor.getUTCFullYear(), anchor.getUTCMonth() + 1, dueDay);
}

export function buildInstallmentPreview({
  totalMinor,
  count,
  rateE4,
  installmentMinor,
  firstDate,
}: {
  totalMinor: bigint;
  count: number;
  rateE4: bigint | null;
  installmentMinor: bigint | null;
  firstDate: string;
}): InstallmentPreview | undefined {
  if (!isCivilDate(firstDate)) return undefined;
  const suggested = suggestedInstallment(totalMinor, rateE4, count);
  const installment = installmentMinor ?? suggested;
  if (installment === undefined || installment <= 0n) return undefined;
  const zeroRate = rateE4 === null || rateE4 === 0n;
  if (zeroRate && installment * BigInt(count - 1) >= totalMinor) {
    return undefined;
  }
  const lastAmount = zeroRate
    ? totalMinor - installment * BigInt(count - 1)
    : installment;
  if (lastAmount <= 0n) return undefined;
  const rows: InstallmentPreviewRow[] = [];
  for (let index = 0; index < count; index++) {
    rows.push({
      number: index + 1,
      date: addMonthsClampedDate(firstDate, index),
      amount: index === count - 1 ? lastAmount : installment,
    });
  }
  return { installment, rows };
}

export function suggestedInstallmentInput(
  preview: InstallmentPreview | undefined,
): string {
  return preview ? formatMinorToDecimal(preview.installment) : "";
}
