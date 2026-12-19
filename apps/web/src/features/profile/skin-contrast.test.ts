import { skins } from "@amuniva/design-tokens";
import { expect, it } from "vitest";
import stylesheet from "../../../../../packages/design-tokens/src/styles.css?raw";

function luminance(hex: string) {
  function channel(index: number) {
    const s = Number.parseInt(hex.slice(index, index + 2), 16) / 255;
    return s <= 0.04045 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  }
  return 0.2126 * channel(0) + 0.7152 * channel(2) + 0.0722 * channel(4);
}

it.each(skins)("meets WCAG AA for normal text on %s", (skin) => {
  const colors = ["bg", "fg"].map((suffix) => {
    const hex = stylesheet.match(
      new RegExp(`--skin-${skin}-${suffix}: #([0-9a-f]{6});`),
    )?.[1];
    if (!hex) throw new Error(`Missing ${skin} ${suffix} token`);
    return luminance(hex);
  });
  const ratio = (Math.max(...colors) + 0.05) / (Math.min(...colors) + 0.05);
  expect(ratio).toBeGreaterThanOrEqual(4.5);
});

it.each([
  ["muted", "ivory", 4.5],
  ["muted", "surface", 4.5],
  ["danger", "peach", 4.5],
  ["ink", "sage", 4.5],
  ["green", "surface", 4.5],
  ["green", "ivory", 4.5],
  ["green", "sage", 3],
  ["green", "peach", 3],
  ["border", "ivory", 3],
  ["border", "surface", 3],
  ["warning", "surface", 4.5],
] as const)(
  "contrasts %s with %s at %d:1",
  (foreground, background, minimum) => {
    const colors = [foreground, background].map((token) => {
      const hex = stylesheet.match(
        new RegExp(`--color-${token}: #([0-9a-f]{6});`),
      )?.[1];
      if (!hex) throw new Error(`Missing color token ${token}`);
      return luminance(hex);
    });
    expect(
      (Math.max(...colors) + 0.05) / (Math.min(...colors) + 0.05),
    ).toBeGreaterThanOrEqual(minimum);
  },
);
