import type { ApiSchemas } from "@amuniva/api-client";
import { isCivilDate } from "../../lib/obligation-dates";

export const RECEIVABLE_TYPE = "RECEIVABLE";

export function isReceivableAccountType(type: string): type is "RECEIVABLE" {
  return type === RECEIVABLE_TYPE;
}

export function isReceivableAccount(
  account: Pick<ApiSchemas["Account"], "type">,
): boolean {
  return isReceivableAccountType(account.type);
}

const FORBIDDEN_RECEIVABLE_TEXT_RE = /[\p{C}\p{Zl}\p{Zp}]/u;

export function normalizeReceivableText(value: string): string {
  return value.trim().normalize("NFC");
}

export function validDebtor(value: string): boolean {
  const raw = value.trim();
  const normalized = normalizeReceivableText(value);
  return (
    normalized !== "" &&
    [...normalized].length <= 120 &&
    !FORBIDDEN_RECEIVABLE_TEXT_RE.test(raw)
  );
}

export function validReceivableNote(value: string): boolean {
  const raw = value.trim();
  const normalized = normalizeReceivableText(value);
  return (
    normalized !== "" &&
    [...normalized].length <= 500 &&
    !FORBIDDEN_RECEIVABLE_TEXT_RE.test(raw)
  );
}

export function validReceivableExpectedDate(value: string): boolean {
  return value >= "1900-01-01" && isCivilDate(value);
}
