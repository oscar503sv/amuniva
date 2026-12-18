import type { Locale } from "./messages";

const regionalLocale = { es: "es-SV", en: "en-US" };

export function formatMoney(
  minorUnits: string,
  locale: Locale,
  currency = "USD",
): string {
  const formatter = new Intl.NumberFormat(regionalLocale[locale], {
    style: "currency",
    currency,
  });
  const exponent = formatter.resolvedOptions().maximumFractionDigits ?? 0;
  const units = BigInt(minorUnits);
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
