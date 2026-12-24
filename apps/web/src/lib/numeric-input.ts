// Ignore typed letters and symbols in numeric fields. Pasted text is left
// intact so validation can report it instead of silently changing an amount.
export function rejectNonNumericTyping(event: InputEvent) {
  if (
    event.inputType === "insertText" &&
    /[^\d\s.,-]/.test(event.data ?? "") &&
    (event.target as Element).matches(
      "[inputmode=decimal],[inputmode=numeric],[data-numeric]",
    )
  )
    event.preventDefault();
}
