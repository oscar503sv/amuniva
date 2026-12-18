import { useId, useState } from "react";
import type {
  ButtonHTMLAttributes,
  InputHTMLAttributes,
  ReactNode,
} from "react";

export function Spinner() {
  return <span className="ui-spinner" aria-hidden="true" />;
}

export function Skeleton() {
  return <div className="ui-skeleton" aria-hidden="true" />;
}

type ButtonProps = ButtonHTMLAttributes<HTMLButtonElement> & {
  busy?: boolean;
  variant?: "primary" | "secondary";
};

export function Button({
  busy = false,
  variant = "primary",
  children,
  type = "button",
  disabled,
  className = "",
  ...props
}: ButtonProps) {
  return (
    <button
      {...props}
      type={type}
      disabled={disabled}
      aria-disabled={busy || undefined}
      aria-busy={busy || undefined}
      onClick={busy ? (event) => event.preventDefault() : props.onClick}
      className={`ui-button ui-button--${variant} ${className}`}
    >
      <span className="ui-button__indicator">{busy && <Spinner />}</span>
      {children}
      <span />
    </button>
  );
}

export type SegmentedOption<T extends string> = {
  value: T;
  label: string;
  ariaLabel?: string;
};

export function SegmentedControl<T extends string>({
  label,
  value,
  options,
  onChange,
  disabled = false,
}: {
  label: string;
  value: T;
  options: readonly SegmentedOption<T>[];
  onChange: (value: T) => void;
  disabled?: boolean;
}) {
  const name = useId();
  const selectedIndex = Math.max(
    0,
    options.findIndex((option) => option.value === value),
  );
  const segmentSize = 100 / options.length;
  return (
    <div
      className={`ui-segmented${disabled ? " ui-segmented--disabled" : ""}`}
      role="radiogroup"
      aria-label={label}
      aria-disabled={disabled || undefined}
    >
      <span
        className="ui-segmented__thumb"
        aria-hidden="true"
        style={{
          inlineSize: `calc(${segmentSize}% - 0.5rem)`,
          insetInlineStart: `calc(${selectedIndex * segmentSize}% + 0.25rem)`,
        }}
      />
      {options.map((option) => (
        <label key={option.value} className="ui-segmented__option">
          <input
            className="ui-segmented__input"
            type="radio"
            name={name}
            value={option.value}
            checked={option.value === value}
            disabled={disabled}
            aria-label={option.ariaLabel ?? option.label}
            onChange={() => onChange(option.value)}
          />
          <span className="ui-segmented__text" aria-hidden="true">
            {option.label}
          </span>
        </label>
      ))}
    </div>
  );
}

export function Field({
  label,
  error,
  hint,
  id,
  trailing,
  "aria-describedby": describedBy,
  ...input
}: InputHTMLAttributes<HTMLInputElement> & {
  label: string;
  error?: string;
  hint?: string;
  trailing?: ReactNode;
}) {
  const generatedId = useId();
  const inputId = id ?? generatedId;
  const hintId = `${inputId}-hint`;
  const errorId = `${inputId}-error`;
  return (
    <div className="ui-field">
      <label htmlFor={inputId}>{label}</label>
      <div
        className={`ui-field__control${trailing ? " ui-field__control--action" : ""}`}
      >
        <input
          {...input}
          id={inputId}
          aria-invalid={error ? true : input["aria-invalid"]}
          aria-describedby={
            [describedBy, hint && hintId, error && errorId]
              .filter(Boolean)
              .join(" ") || undefined
          }
        />
        {trailing}
      </div>
      {hint && (
        <span id={hintId} className="ui-field__hint">
          {hint}
        </span>
      )}
      <div aria-live="polite">
        {error && (
          <span id={errorId} className="ui-field__error">
            {error}
          </span>
        )}
      </div>
    </div>
  );
}

export function PasswordField({
  label,
  error,
  hint,
  id,
  showPasswordLabel,
  hidePasswordLabel,
  resetKey,
  ...input
}: Omit<InputHTMLAttributes<HTMLInputElement>, "type"> & {
  label: string;
  error?: string;
  hint?: string;
  showPasswordLabel: string;
  hidePasswordLabel: string;
  resetKey?: unknown;
}) {
  const generatedId = useId();
  const inputId = id ?? generatedId;
  const [visible, setVisible] = useState(false);
  const [lastResetKey, setLastResetKey] = useState(resetKey);
  if (resetKey !== lastResetKey) {
    setLastResetKey(resetKey);
    setVisible(false);
  }
  return (
    <Field
      {...input}
      id={inputId}
      label={label}
      error={error}
      hint={hint}
      type={visible ? "text" : "password"}
      trailing={
        <button
          type="button"
          className="ui-password-toggle"
          aria-label={visible ? hidePasswordLabel : showPasswordLabel}
          aria-controls={inputId}
          onClick={() => setVisible((current) => !current)}
        >
          <svg
            aria-hidden="true"
            viewBox="0 0 24 24"
            width="20"
            height="20"
            fill="none"
            stroke="currentColor"
            strokeWidth="1.8"
            strokeLinecap="round"
            strokeLinejoin="round"
          >
            {visible ? (
              <>
                <path d="M3 3l18 18" />
                <path d="M10.6 10.6a2 2 0 002.8 2.8" />
                <path d="M9.9 5.2A10.4 10.4 0 0112 5c5 0 8.5 4.2 9.5 7-.4 1.1-1.4 2.7-3.1 4.1" />
                <path d="M6.2 6.6C4.3 8 3 10 2.5 12c1 2.8 4.5 7 9.5 7 1.4 0 2.7-.3 3.8-.8" />
              </>
            ) : (
              <>
                <path d="M2.5 12C3.5 9.2 7 5 12 5s8.5 4.2 9.5 7c-1 2.8-4.5 7-9.5 7S3.5 14.8 2.5 12z" />
                <circle cx="12" cy="12" r="3" />
              </>
            )}
          </svg>
        </button>
      }
    />
  );
}

export function Card({
  children,
  className = "",
}: {
  children: ReactNode;
  className?: string;
}) {
  return <div className={`ui-card ${className}`}>{children}</div>;
}

export function Alert({
  children,
  tone = "error",
}: {
  children?: ReactNode;
  tone?: "error" | "success";
}) {
  return (
    <div
      aria-live={tone === "error" ? "assertive" : "polite"}
      aria-atomic="true"
    >
      {children && (
        <div className={`ui-alert ui-alert--${tone}`}>{children}</div>
      )}
    </div>
  );
}

export function AppShell({
  brand,
  navigation,
  navigationLabel,
  actions,
  skipLabel,
  children,
}: {
  brand: ReactNode;
  navigation: ReactNode;
  navigationLabel: string;
  actions: ReactNode;
  skipLabel: string;
  children: ReactNode;
}) {
  return (
    <div className="ui-shell">
      <a className="ui-skip" href="#main-content">
        {skipLabel}
      </a>
      <header className="ui-shell__header">
        {brand}
        {actions}
      </header>
      <nav className="ui-shell__nav" aria-label={navigationLabel}>
        {navigation}
      </nav>
      <main className="ui-shell__content" id="main-content" tabIndex={-1}>
        {children}
      </main>
    </div>
  );
}
