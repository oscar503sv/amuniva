export const MIN_EFFECTIVE_DATE = "1970-01-01";

export const DATE_ONLY_RE = /^(\d{4})-(\d{2})-(\d{2})$/;

export function todayInTimeZone(
  timeZone: string,
  now: Date = new Date(),
): string {
  const parts = new Intl.DateTimeFormat("en-US", {
    timeZone,
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
  }).formatToParts(now);
  const value = (type: Intl.DateTimeFormatPartTypes) =>
    parts.find((part) => part.type === type)?.value ?? "";
  return `${value("year")}-${value("month")}-${value("day")}`;
}

export function todayLocal(now: Date = new Date()): string {
  const year = now.getFullYear();
  const month = String(now.getMonth() + 1).padStart(2, "0");
  const day = String(now.getDate()).padStart(2, "0");
  return `${year}-${month}-${day}`;
}

export type DateValidationError = "empty" | "invalid" | "tooOld" | "future";

export function validateEffectiveDate(
  value: string,
  today: string,
): DateValidationError | null {
  if (value === "") return "empty";
  const match = DATE_ONLY_RE.exec(value);
  if (!match) return "invalid";
  const year = Number(match[1]);
  const month = Number(match[2]);
  const day = Number(match[3]);
  const candidate = new Date(Date.UTC(year, month - 1, day));
  if (
    candidate.getUTCFullYear() !== year ||
    candidate.getUTCMonth() !== month - 1 ||
    candidate.getUTCDate() !== day
  ) {
    return "invalid";
  }
  if (value < MIN_EFFECTIVE_DATE) return "tooOld";
  if (value > today) return "future";
  return null;
}
