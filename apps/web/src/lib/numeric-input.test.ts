import { afterEach, beforeEach, expect, it } from "vitest";
import { rejectNonNumericTyping } from "./numeric-input";

beforeEach(() =>
  document.addEventListener("beforeinput", rejectNonNumericTyping),
);
afterEach(() => {
  document.removeEventListener("beforeinput", rejectNonNumericTyping);
  document.body.replaceChildren();
});

function accepts(
  attributes: Record<string, string>,
  data: string,
  inputType = "insertText",
) {
  const input = document.createElement("input");
  for (const [name, value] of Object.entries(attributes))
    input.setAttribute(name, value);
  document.body.append(input);
  return input.dispatchEvent(
    new InputEvent("beforeinput", {
      bubbles: true,
      cancelable: true,
      data,
      inputType,
    }),
  );
}

it.each<Record<string, string>>([
  { inputmode: "decimal" },
  { inputmode: "numeric" },
  { inputmode: "text", "data-numeric": "" },
])("blocks typed letters and symbols in %o", (attributes) => {
  for (const key of ["a", "ñ", "e", "$", "+"])
    expect(accepts(attributes, key)).toBe(false);
  for (const key of ["0", "9", ".", ",", "-", " "])
    expect(accepts(attributes, key)).toBe(true);
});

it("leaves text fields and pasted values alone", () => {
  expect(accepts({}, "a")).toBe(true);
  expect(accepts({ inputmode: "text" }, "a")).toBe(true);
  expect(accepts({ inputmode: "decimal" }, "$20", "insertFromPaste")).toBe(
    true,
  );
});
