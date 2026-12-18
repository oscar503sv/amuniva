export const MAX_MINOR_UNITS = 100000000000000n;

export type AmountParseError = "empty" | "format" | "zero" | "tooLarge";

export type AmountParseResult =
  | { ok: true; minor: bigint; canonical: string }
  | { ok: false; reason: AmountParseError };

const WHOLE_RE = /^[0-9]+$/;
const GROUPED_RE = /^[1-9][0-9]{0,2}([.,])[0-9]{3}(?:\1[0-9]{3})*$/;
const FRACTION_RE = /^[0-9]{1,2}$/;

// The last punctuation mark is decimal only when followed by one or two digits.
export function parseAmountToMinor(input: string): AmountParseResult {
  if (input === "") return { ok: false, reason: "empty" };
  if (/[^0-9.,]/.test(input)) return { ok: false, reason: "format" };

  const lastSeparator = Math.max(
    input.lastIndexOf("."),
    input.lastIndexOf(","),
  );
  const hasDecimal =
    lastSeparator >= 0 && FRACTION_RE.test(input.slice(lastSeparator + 1));
  const wholePart = hasDecimal ? input.slice(0, lastSeparator) || "0" : input;
  const fractionPart = hasDecimal ? input.slice(lastSeparator + 1) : "";
  const grouped = GROUPED_RE.exec(wholePart);

  if (
    !WHOLE_RE.test(wholePart) &&
    (!grouped || (hasDecimal && grouped[1] === input[lastSeparator]))
  ) {
    return { ok: false, reason: "format" };
  }

  const whole = BigInt(wholePart.replace(/[.,]/g, ""));
  const fraction = BigInt(fractionPart.padEnd(2, "0"));
  const minor = whole * 100n + fraction;

  if (minor === 0n) return { ok: false, reason: "zero" };
  if (minor > MAX_MINOR_UNITS) return { ok: false, reason: "tooLarge" };

  return {
    ok: true,
    minor,
    canonical: `${minor / 100n}.${(minor % 100n).toString().padStart(2, "0")}`,
  };
}

function currencyExponent(currency: string): number {
  const options = new Intl.NumberFormat("en-US", {
    style: "currency",
    currency,
  }).resolvedOptions();
  return options.maximumFractionDigits ?? 2;
}

// Converts an API Money value (fixed decimal string such as "-12.50") into
// minor units without using floating point.
export function moneyStringToMinor(value: string, currency = "USD"): string {
  const negative = value.startsWith("-");
  const unsigned = negative ? value.slice(1) : value;
  const [whole = "0", fraction = ""] = unsigned.split(".");
  const exponent = currencyExponent(currency);
  const padded = fraction.padEnd(exponent, "0").slice(0, exponent);
  const digits = BigInt(`${whole}${padded || ""}` || "0");
  const sign = negative && digits !== 0n ? "-" : "";
  return `${sign}${digits.toString()}`;
}
