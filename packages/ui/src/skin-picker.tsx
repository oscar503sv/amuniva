import { useId } from "react";
import { skins } from "@amuniva/design-tokens";
import type { Skin } from "@amuniva/design-tokens";

const skinLabels = {
  green: ["Verde de marca", "Brand green"],
  sage: ["Salvia", "Sage"],
  moss: ["Musgo", "Moss"],
  clay: ["Arcilla", "Clay"],
  terracotta: ["Terracota", "Terracotta"],
  sand: ["Arena", "Sand"],
  ocean: ["Océano", "Ocean"],
  plum: ["Ciruela", "Plum"],
  charcoal: ["Carbón", "Charcoal"],
} as const satisfies Record<Skin, readonly [string, string]>;

export function SkinPicker({
  name,
  label,
  locale,
  value,
  onChange,
  defaultLabel,
  disabled,
  error,
}: {
  name: string;
  label: string;
  locale: "es" | "en";
  value: Skin | null;
  onChange: (value: Skin | null) => void;
  defaultLabel?: string;
  disabled?: boolean;
  error?: string;
}) {
  const errorId = useId();
  return (
    <fieldset
      className="ui-skin-picker"
      disabled={disabled}
      aria-describedby={error ? errorId : undefined}
    >
      <legend>{label}</legend>
      <div className="ui-skin-picker__choices">
        {defaultLabel && (
          <label className="ui-skin-picker__choice">
            <input
              type="radio"
              name={name}
              aria-label={defaultLabel}
              checked={value === null}
              onChange={() => onChange(null)}
            />
            <span>{defaultLabel}</span>
          </label>
        )}
        {skins.map((color) => {
          const colorLabel = skinLabels[color][locale === "es" ? 0 : 1];
          return (
            <label
              className="ui-skin-picker__choice"
              key={color}
              title={colorLabel}
            >
              <input
                type="radio"
                name={name}
                value={color}
                aria-label={colorLabel}
                checked={value === color}
                onChange={() => onChange(color)}
              />
              <span>
                <span
                  aria-hidden="true"
                  className="ui-skin-picker__swatch"
                  data-skin={color}
                />
              </span>
            </label>
          );
        })}
      </div>
      {error && (
        <p id={errorId} role="alert">
          {error}
        </p>
      )}
    </fieldset>
  );
}
