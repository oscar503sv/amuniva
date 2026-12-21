import { useId } from "react";
import { Icon, type IconName } from "./icon";

export type SegmentedOption<T extends string> = {
  value: T;
  label: string;
  ariaLabel?: string;
  icon?: IconName;
};

export function SegmentedControl<T extends string>({
  label,
  name,
  errorId,
  value,
  options,
  onChange,
  disabled = false,
}: {
  label: string;
  name?: string;
  errorId?: string;
  value: T;
  options: readonly SegmentedOption<T>[];
  onChange: (value: T) => void;
  disabled?: boolean;
}) {
  const generatedName = useId();
  const selectedIndex = Math.max(
    0,
    options.findIndex((option) => option.value === value),
  );
  return (
    <div
      className="ui-segmented"
      role="radiogroup"
      aria-label={label}
      aria-disabled={disabled || undefined}
      aria-invalid={errorId ? true : undefined}
      aria-describedby={errorId}
      data-count={options.length}
      data-selected={selectedIndex}
    >
      {options.map((option) => (
        <label key={option.value} className="ui-segmented__option">
          <input
            className="ui-segmented__input"
            type="radio"
            name={name ?? generatedName}
            value={option.value}
            checked={option.value === value}
            disabled={disabled}
            aria-label={option.ariaLabel ?? option.label}
            onChange={() => onChange(option.value)}
          />
          <span className="ui-segmented__thumb" aria-hidden="true" />
          <span className="ui-segmented__text" aria-hidden="true">
            {option.icon && <Icon name={option.icon} />}
            {option.label}
          </span>
        </label>
      ))}
    </div>
  );
}
