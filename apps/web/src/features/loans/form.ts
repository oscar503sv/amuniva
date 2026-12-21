import type { ApiSchemas } from "@amuniva/api-client";
import { isCivilDate } from "../../lib/obligation-dates";

export type LoanAccountType = "LOAN" | "INFORMAL_DEBT";

export const loanAccountTypes: readonly LoanAccountType[] = [
  "LOAN",
  "INFORMAL_DEBT",
];

export function isLoanAccountType(type: string): type is LoanAccountType {
  return (loanAccountTypes as readonly string[]).includes(type);
}

export const FORBIDDEN_LOAN_TEXT_RE = /[\p{C}\p{Zl}\p{Zp}]/u;

export function normalizeLoanText(value: string): string {
  return value.trim().normalize("NFC");
}

export function validCreditor(value: string): boolean {
  const raw = value.trim();
  const normalized = normalizeLoanText(value);
  return (
    normalized !== "" &&
    [...normalized].length <= 120 &&
    !FORBIDDEN_LOAN_TEXT_RE.test(raw)
  );
}

function rateE4(raw: string): bigint | undefined {
  if (!/^\d+(?:\.\d{1,4})?$/.test(raw)) return undefined;
  const [whole = "0", fraction = ""] = raw.split(".");
  try {
    const scaled =
      BigInt(whole) * 10000n + BigInt((fraction + "0000").slice(0, 4));
    return scaled <= 9_999_999n ? scaled : undefined;
  } catch {
    return undefined;
  }
}

export function validRate(value: string): boolean {
  return rateE4(value) !== undefined;
}

export function normalizeRate(value: string): string {
  const scaled = rateE4(value.trim());
  if (scaled === undefined) return value.trim();
  const whole = scaled / 10000n;
  const fraction = scaled % 10000n;
  if (fraction === 0n) return whole.toString();
  return `${whole.toString()}.${fraction.toString().padStart(4, "0").replace(/0+$/, "")}`;
}

export function validTerm(value: string): number | undefined {
  if (!/^\d+$/.test(value)) return undefined;
  const term = Number(value);
  return Number.isSafeInteger(term) && term >= 1 && term <= 600
    ? term
    : undefined;
}

export function validPaymentDay(value: string): number | undefined {
  if (!/^\d+$/.test(value)) return undefined;
  const day = Number(value);
  return Number.isSafeInteger(day) && day >= 1 && day <= 31 ? day : undefined;
}

export function validLoanStartDate(value: string): boolean {
  return value >= "1900-01-01" && isCivilDate(value);
}

export function isLoanType(account: ApiSchemas["Account"]): boolean {
  return account.type === "LOAN" || account.type === "INFORMAL_DEBT";
}
