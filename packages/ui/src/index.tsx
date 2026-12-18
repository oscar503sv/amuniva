import { useId } from "react";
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

export function Field({
  label,
  error,
  hint,
  id,
  "aria-describedby": describedBy,
  ...input
}: InputHTMLAttributes<HTMLInputElement> & {
  label: string;
  error?: string;
  hint?: string;
}) {
  const generatedId = useId();
  const inputId = id ?? generatedId;
  const hintId = `${inputId}-hint`;
  const errorId = `${inputId}-error`;
  return (
    <div className="ui-field">
      <label htmlFor={inputId}>{label}</label>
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
