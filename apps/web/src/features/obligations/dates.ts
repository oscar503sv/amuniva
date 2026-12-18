import type { Locale, Message } from "../../lib/messages";
import type {
  ObligationOccurrence,
  ObligationRecurrence,
} from "../../lib/queries/obligations";

export const DATE_ONLY_RE = /^(\d{4})-(\d{2})-(\d{2})$/;
export const MAX_RANGE_DAYS = 365;
export const MIN_OBLIGATION_DATE = "1900-01-01";

const regionalLocale = { es: "es-SV", en: "en-US" };

function pad(value: number): string {
  return String(value).padStart(2, "0");
}

export function parseCivilDate(value: string): Date | null {
  const match = DATE_ONLY_RE.exec(value);
  if (!match) return null;
  const year = Number(match[1]);
  const month = Number(match[2]);
  const day = Number(match[3]);
  if (year < 1900 || month < 1 || month > 12 || day < 1 || day > 31)
    return null;
  const date = new Date(Date.UTC(year, month - 1, day));
  if (
    date.getUTCFullYear() !== year ||
    date.getUTCMonth() !== month - 1 ||
    date.getUTCDate() !== day
  )
    return null;
  return date;
}

export function civilDate(date: Date): string {
  return `${date.getUTCFullYear()}-${pad(date.getUTCMonth() + 1)}-${pad(date.getUTCDate())}`;
}

export function isCivilDate(value: string): boolean {
  return value >= MIN_OBLIGATION_DATE && parseCivilDate(value) !== null;
}

export function addDays(value: string, days: number): string {
  const date = parseCivilDate(value);
  if (!date) return value;
  date.setUTCDate(date.getUTCDate() + days);
  return civilDate(date);
}

export function daysBetween(from: string, to: string): number {
  const start = parseCivilDate(from);
  const end = parseCivilDate(to);
  if (!start || !end) return Number.NaN;
  return Math.round((end.getTime() - start.getTime()) / 86_400_000);
}

export function validOccurrenceRange(from: string, to: string): boolean {
  if (!isCivilDate(from) || !isCivilDate(to) || to < from) return false;
  return daysBetween(from, to) <= MAX_RANGE_DAYS;
}

export function monthBounds(today: string): { from: string; to: string } {
  const date = parseCivilDate(today);
  if (!date) return { from: today, to: today };
  const year = date.getUTCFullYear();
  const month = date.getUTCMonth();
  return {
    from: `${year}-${pad(month + 1)}-01`,
    to: civilDate(new Date(Date.UTC(year, month + 1, 0))),
  };
}

export function formatCivilDate(value: string, locale: Locale): string {
  const date = parseCivilDate(value);
  if (!date) return value;
  return new Intl.DateTimeFormat(regionalLocale[locale], {
    dateStyle: "medium",
    timeZone: "UTC",
  }).format(date);
}

export function formatCivilLongDate(value: string, locale: Locale): string {
  const date = parseCivilDate(value);
  if (!date) return value;
  return new Intl.DateTimeFormat(regionalLocale[locale], {
    dateStyle: "full",
    timeZone: "UTC",
  }).format(date);
}

export function monthDays(year: number, month: number): number {
  return new Date(Date.UTC(year, month, 0)).getUTCDate();
}

export type RecurrenceGroupKey =
  "overdue" | "today" | "week" | "month" | "past" | "later";

const GROUP_ORDER: readonly RecurrenceGroupKey[] = [
  "overdue",
  "today",
  "week",
  "month",
  "past",
  "later",
];

export type GroupedOccurrences = {
  key: RecurrenceGroupKey;
  occurrences: ObligationOccurrence[];
}[];

function groupFor(
  occurrence: ObligationOccurrence,
  today: string,
): RecurrenceGroupKey {
  if (occurrence.status === "PENDING" && occurrence.dueDate < today)
    return "overdue";
  if (occurrence.dueDate === today) return "today";
  if (occurrence.dueDate > today) {
    if (occurrence.dueDate <= addDays(today, 7)) return "week";
    if (occurrence.dueDate <= addDays(today, 30)) return "month";
    return "later";
  }
  return "past";
}

export function groupOccurrences(
  occurrences: readonly ObligationOccurrence[],
  today: string,
): GroupedOccurrences {
  const groups = new Map<RecurrenceGroupKey, ObligationOccurrence[]>();
  for (const occurrence of occurrences) {
    const key = groupFor(occurrence, today);
    const bucket = groups.get(key) ?? [];
    bucket.push(occurrence);
    groups.set(key, bucket);
  }
  return GROUP_ORDER.filter((key) => groups.has(key)).map((key) => ({
    key,
    occurrences: (groups.get(key) ?? []).sort((a, b) =>
      a.dueDate === b.dueDate
        ? a.id.localeCompare(b.id)
        : a.dueDate.localeCompare(b.dueDate),
    ),
  }));
}

function isoWeekday(date: Date): number {
  return ((date.getUTCDay() + 6) % 7) + 1;
}

export function validRecurrence(rec: ObligationRecurrence): boolean {
  const interval = rec.interval;
  if (!Number.isInteger(interval) || interval < 1 || interval > 12)
    return false;
  if (rec.frequency === "WEEKLY")
    return (
      rec.dayOfWeek != null &&
      Number.isInteger(rec.dayOfWeek) &&
      rec.dayOfWeek >= 1 &&
      rec.dayOfWeek <= 7
    );
  if (rec.frequency === "MONTHLY")
    return (
      rec.dayOfMonth != null &&
      Number.isInteger(rec.dayOfMonth) &&
      rec.dayOfMonth >= 1 &&
      rec.dayOfMonth <= 31
    );
  if (rec.frequency === "YEARLY")
    return (
      rec.monthOfYear != null &&
      Number.isInteger(rec.monthOfYear) &&
      rec.monthOfYear >= 1 &&
      rec.monthOfYear <= 12 &&
      rec.dayOfMonth != null &&
      Number.isInteger(rec.dayOfMonth) &&
      rec.dayOfMonth >= 1 &&
      rec.dayOfMonth <= monthDays(2000, rec.monthOfYear)
    );
  return false;
}

function matchesRecurrence(
  day: Date,
  start: Date,
  rec: ObligationRecurrence,
): boolean {
  const year = day.getUTCFullYear();
  const month = day.getUTCMonth() + 1;
  const date = day.getUTCDate();
  const startYear = start.getUTCFullYear();
  const startMonth = start.getUTCMonth() + 1;
  const interval = rec.interval;

  if (rec.frequency === "WEEKLY" && rec.dayOfWeek != null) {
    const startIso = isoWeekday(start);
    const firstMonday = new Date(start);
    firstMonday.setUTCDate(firstMonday.getUTCDate() - (startIso - 1));
    const days = Math.round(
      (day.getTime() - firstMonday.getTime()) / 86_400_000,
    );
    const week = Math.floor(days / 7);
    return week % interval === 0 && isoWeekday(day) === rec.dayOfWeek;
  }
  if (rec.frequency === "MONTHLY" && rec.dayOfMonth != null) {
    const delta = (year - startYear) * 12 + (month - startMonth);
    return (
      delta % interval === 0 &&
      date === Math.min(rec.dayOfMonth, monthDays(year, month))
    );
  }
  if (
    rec.frequency === "YEARLY" &&
    rec.monthOfYear != null &&
    rec.dayOfMonth != null
  ) {
    return (
      (year - startYear) % interval === 0 &&
      month === rec.monthOfYear &&
      date === Math.min(rec.dayOfMonth, monthDays(year, month))
    );
  }
  return false;
}

export function nextOccurrenceDates(
  rec: ObligationRecurrence,
  startDate: string,
  endDate: string | null,
  fromDate: string,
  count = 5,
): string[] {
  if (!validRecurrence(rec)) return [];
  const start = parseCivilDate(startDate);
  if (!start) return [];
  const end = endDate ? parseCivilDate(endDate) : null;
  if (endDate && !end) return [];
  const floor = parseCivilDate(fromDate);
  if (!floor) return [];
  let day = new Date(Math.max(start.getTime(), floor.getTime()));
  if (end && day > end) return [];
  const result: string[] = [];
  // Covers yearly rules with interval 12 without unbounded iteration.
  for (let index = 0; index < 8000 && result.length < count; index++) {
    if (end && day > end) break;
    if (matchesRecurrence(day, start, rec)) result.push(civilDate(day));
    day = new Date(day.getTime() + 86_400_000);
  }
  return result;
}

export function formatWeekdayName(dayOfWeek: number, locale: Locale): string {
  const date = new Date(Date.UTC(2024, 0, dayOfWeek));
  return new Intl.DateTimeFormat(regionalLocale[locale], {
    weekday: "long",
    timeZone: "UTC",
  }).format(date);
}

export function formatMonthName(monthOfYear: number, locale: Locale): string {
  const date = new Date(Date.UTC(2000, monthOfYear - 1, 15));
  return new Intl.DateTimeFormat(regionalLocale[locale], {
    month: "long",
    timeZone: "UTC",
  }).format(date);
}

function weekdayName(dayOfWeek: number, locale: Locale): string {
  return formatWeekdayName(dayOfWeek, locale);
}

function monthName(monthOfYear: number, locale: Locale): string {
  return formatMonthName(monthOfYear, locale);
}

export function recurrenceLabel(
  rec: ObligationRecurrence,
  locale: Locale,
  t: Record<Message, string>,
): string {
  const interval = rec.interval;
  let label: string;
  if (rec.frequency === "WEEKLY" && rec.dayOfWeek != null) {
    const weekday = weekdayName(rec.dayOfWeek, locale);
    label =
      interval === 1
        ? t.obligationsRuleWeekly.replace("{weekday}", weekday)
        : t.obligationsRuleEveryWeeks
            .replace("{n}", String(interval))
            .replace("{weekday}", weekday);
  } else if (rec.frequency === "MONTHLY" && rec.dayOfMonth != null) {
    const day = String(rec.dayOfMonth);
    label =
      interval === 1
        ? t.obligationsRuleMonthly.replace("{day}", day)
        : t.obligationsRuleEveryMonths
            .replace("{n}", String(interval))
            .replace("{day}", day);
  } else if (
    rec.frequency === "YEARLY" &&
    rec.dayOfMonth != null &&
    rec.monthOfYear != null
  ) {
    const day = String(rec.dayOfMonth);
    const month = monthName(rec.monthOfYear, locale);
    label =
      interval === 1
        ? t.obligationsRuleYearly
            .replace("{day}", day)
            .replace("{month}", month)
        : t.obligationsRuleEveryYears
            .replace("{n}", String(interval))
            .replace("{day}", day)
            .replace("{month}", month);
  } else {
    return "";
  }
  if (
    (rec.frequency === "MONTHLY" || rec.frequency === "YEARLY") &&
    rec.dayOfMonth != null &&
    rec.dayOfMonth > 28
  ) {
    return label + t.obligationsRuleMonthEnd;
  }
  return label;
}
