import { useId } from "react";

// The API stores notes as one line and rejects control characters.
export function noteText(data: FormData) {
  return String(data.get("note") ?? "")
    .replace(/\s+/g, " ")
    .trim();
}

export function NoteField({
  label,
  hint,
  disabled,
  required,
}: {
  label: string;
  hint: string;
  disabled?: boolean;
  required?: boolean;
}) {
  const id = useId();
  return (
    <div className="ui-field">
      <label htmlFor={id}>{label}</label>
      <span id={id + "-hint"} className="ui-field__hint">
        {hint}
      </span>
      <textarea
        id={id}
        aria-describedby={id + "-hint"}
        name="note"
        rows={4}
        required={required}
        disabled={disabled}
        maxLength={1000}
        autoComplete="off"
        spellCheck={false}
      />
    </div>
  );
}
