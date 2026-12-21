import { todayInTimeZone } from "../../lib/effective-date";

export function currentPeriod(timeZone: string, now = new Date()): string {
  return todayInTimeZone(timeZone, now).slice(0, 7);
}

function periodDate(period: string, monthOffset: number, day = 1) {
  const year = Number(period.slice(0, 4));
  const month = Number(period.slice(5));
  return new Date(Date.UTC(year, month - 1 + monthOffset, day));
}

export function shiftPeriod(period: string, months: number): string {
  return periodDate(period, months).toISOString().slice(0, 7);
}

export function periodDates(period: string) {
  return {
    from: period + "-01",
    to: periodDate(period, 1, 0).toISOString().slice(0, 10),
  };
}
