import { panel } from "./catalogs/panel";

export function elapsed(
  locale: keyof typeof panel,
  seconds: number,
  mode: "duration" | "ago",
) {
  const relative = mode === "ago";
  if (seconds < 60) return relative ? panel[locale].now : "<1 min";
  const [value, unit] =
    seconds < 3600
      ? ([Math.floor(seconds / 60), "minute"] as const)
      : seconds < 86400
        ? ([Math.floor(seconds / 3600), "hour"] as const)
        : ([Math.floor(seconds / 86400), "day"] as const);
  return relative
    ? new Intl.RelativeTimeFormat(locale, { style: "short" }).format(
        -value,
        unit,
      )
    : new Intl.NumberFormat(locale, { style: "unit", unit }).format(value);
}
