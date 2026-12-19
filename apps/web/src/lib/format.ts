import type { Locale } from "./messages";

const regionalLocale = { es: "es-SV", en: "en-US" };

export function formatMoney(
  minorUnits: string,
  locale: Locale,
  currency = "USD",
  { hidden = false, showPlus = false } = {},
): string {
  const formatter = new Intl.NumberFormat(regionalLocale[locale], {
    style: "currency",
    currency,
    signDisplay: showPlus ? "always" : "auto",
  });
  const exponent = formatter.resolvedOptions().maximumFractionDigits ?? 0;
  const units = BigInt(minorUnits);
  if (hidden) {
    return formatter
      .formatToParts(units < 0n ? -0 : 0)
      .map(({ type, value }) => {
        if (type === "integer") return "••••";
        if (type === "decimal" || type === "fraction") return "";
        return value;
      })
      .join("");
  }
  if (exponent === 0) return formatter.format(units);

  const divisor = 10n ** BigInt(exponent);
  const whole = units / divisor;
  const fraction = units < 0n ? -(units % divisor) : units % divisor;
  const localizedFraction = new Intl.NumberFormat(regionalLocale[locale], {
    useGrouping: false,
    minimumIntegerDigits: exponent,
  }).format(fraction);

  // Negative zero preserves the sign when the amount is between -1 and 0.
  return formatter
    .formatToParts(whole === 0n && units < 0n ? -0 : whole)
    .map((part) => (part.type === "fraction" ? localizedFraction : part.value))
    .join("");
}

export function formatPercentage(value: number, locale: Locale): string {
  return new Intl.NumberFormat(regionalLocale[locale], {
    style: "percent",
    maximumFractionDigits: 2,
  }).format(value / 100);
}

export function formatDate(
  instant: Date,
  locale: Locale,
  timeZone: string,
): string {
  return new Intl.DateTimeFormat(regionalLocale[locale], {
    dateStyle: "medium",
    timeZone,
  }).format(instant);
}

export function usdMinor(decimal: string): bigint {
  const [whole = "0", fraction = ""] = decimal.replace(/^-/, "").split(".");
  const minor = BigInt(whole) * 100n + BigInt(fraction.padEnd(2, "0"));
  return decimal.startsWith("-") ? -minor : minor;
}
