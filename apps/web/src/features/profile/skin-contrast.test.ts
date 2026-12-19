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
