export { SkinPicker } from "./skin-picker";
import { Icon } from "./icon";
import type { IconName } from "./icon";
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useId,
  useImperativeHandle,
  useRef,
  useState,
} from "react";
import type {
  ButtonHTMLAttributes,
  ComponentPropsWithRef,
  InputHTMLAttributes,
  KeyboardEvent,
  ReactNode,
  Ref,
} from "react";

export { Avatar, type AvatarIcon } from "./avatar";
export { Icon, type IconName } from "./icon";

export function Spinner() {
  return <span className="ui-spinner" aria-hidden="true" />;
}

type SkeletonShape = "line" | "block" | "card" | "row";

export function Skeleton({ shape = "line" }: { shape?: SkeletonShape }) {
  return (
    <div
      className={`ui-skeleton ui-skeleton--${shape}`}
      aria-hidden="true"
      aria-busy="true"
      inert
    />
  );
}

const layouts = {
  text: ["line", "line"],
  summary: ["block", "block"],
  card: ["card"],
  cards: ["card", "card"],
  list: ["row", "row", "row"],
  form: ["line", "block", "line", "block", "line", "block"],
  page: ["line", "card", "row", "row"],
} as const satisfies Record<string, readonly SkeletonShape[]>;

export type LoadingLayout = keyof typeof layouts;

const LoadingContext = createContext<((label: string) => () => void) | null>(
  null,
);

// A page can contain several independently loading sections. Keep one live
// region mounted, outside the inert shapes, until the last section is ready.
export function LoadingGroup({ children }: { children: ReactNode }) {
  const status = useRef<HTMLParagraphElement>(null);
  const pending = useRef(0);
  const register = useCallback((label: string) => {
    if (++pending.current === 1 && status.current)
      status.current.textContent = label;
    return () => {
      if (--pending.current === 0 && status.current)
        status.current.textContent = "";
    };
  }, []);
  return (
    <LoadingContext.Provider value={register}>
      <p className="ui-loading__status" role="status" ref={status} />
      {children}
    </LoadingContext.Provider>
  );
}

export function LoadingState({
  label,
  layout = "text",
  immediate = false,
}: {
  label: string;
  layout?: LoadingLayout;
  immediate?: boolean;
}) {
  const register = useContext(LoadingContext);
  const status = useRef<HTMLParagraphElement>(null);
  const [visible, setVisible] = useState(immediate);
  useEffect(() => {
    if (register) return register(label);
    if (status.current) status.current.textContent = label;
  }, [label, register]);
  useEffect(() => {
    if (immediate) return;
    const timer = window.setTimeout(() => setVisible(true), 175);
    return () => window.clearTimeout(timer);
  }, [immediate]);
  return (
    <div className="ui-loading">
      {!register && (
        <p className="ui-loading__status" role="status" ref={status} />
      )}
      <div
        aria-busy="true"
        className={`ui-loading__skeletons ui-loading--${layout}`}
        data-visible={visible}
      >
        {layouts[layout].map((shape, index) => (
          <Skeleton key={index} shape={shape} />
        ))}
      </div>
    </div>
  );
}

type ButtonProps = ButtonHTMLAttributes<HTMLButtonElement> & {
  busy?: boolean;
  variant?: "primary" | "secondary" | "danger" | "quiet";
  icon?: IconName;
};

export function Button({
  busy = false,
  icon,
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
      {busy && <Spinner />}
      <span className="ui-button__label">
        {icon && <Icon name={icon} />}
        {children}
      </span>
    </button>
  );
}

export function Select({
  className = "",
  ...props
}: Omit<ComponentPropsWithRef<"select">, "multiple" | "size">) {
  return (
    <span className="ui-picker">
      <select {...props} className={`ui-control ${className}`} />
      <Icon name="chevronDown" />
    </span>
  );
}

export function DateInput({
  className = "",
  ...props
}: Omit<ComponentPropsWithRef<"input">, "type" | "children">) {
  return (
    <span className="ui-picker">
      <input {...props} type="date" className={`ui-control ${className}`} />
      <Icon name="calendar" />
    </span>
  );
}

export type SegmentedOption<T extends string> = {
  value: T;
  label: string;
  ariaLabel?: string;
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
          aria-invalid={error ? true : (input["aria-invalid"] ?? false)}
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
          disabled={input.disabled}
          onClick={() => setVisible((current) => !current)}
        >
          <Icon name={visible ? "eyeOff" : "eye"} />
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
  tone?: "error" | "success" | "warning";
}) {
  return (
    <div
      className="ui-notice"
      aria-live={tone === "error" ? "assertive" : "polite"}
      aria-atomic="true"
    >
      {children && (
        <div className={`ui-alert ui-alert--${tone}`}>
          <Icon name={tone === "success" ? "check" : "alert"} />
          {children}
        </div>
      )}
    </div>
  );
}

export function ErrorState({
  message,
  retryLabel,
  onRetry,
  retryDisabled,
  busy,
  children,
}: {
  message?: string;
  retryLabel: string;
  onRetry: () => void;
  retryDisabled?: boolean;
  busy?: boolean;
  children?: ReactNode;
}) {
  return (
    <div className="ui-error-state">
      <Alert>{message}</Alert>
      {children}
      <Button
        variant="secondary"
        onClick={onRetry}
        disabled={retryDisabled}
        busy={busy}
      >
        {retryLabel}
      </Button>
    </div>
  );
}

export function EmptyState({
  icon,
  title,
  description,
  action,
  children,
}: {
  icon: IconName;
  title?: string;
  description?: ReactNode;
  action?: ReactNode;
  children?: ReactNode;
}) {
  return (
    <div className="ui-empty">
      <Icon name={icon} />
      {title && <p className="ui-empty__title">{title}</p>}
      {description && <p>{description}</p>}
      {action}
      {children}
    </div>
  );
}

const dialogFocusSelector =
  'a[href], button, input, select, textarea, summary, [tabindex], [contenteditable="true"]';

export function keepDialogFocus(event: KeyboardEvent<HTMLDialogElement>) {
  const dialog = event.currentTarget;
  if (
    event.key !== "Tab" ||
    !(event.target instanceof Element) ||
    event.target.closest("dialog") !== dialog
  )
    return;

  const focusable = [
    ...dialog.querySelectorAll<HTMLElement>(dialogFocusSelector),
  ].filter(
    (element) =>
      element.tabIndex >= 0 &&
      !element.matches(":disabled") &&
      !element.closest("[inert]") &&
      element.closest("dialog") === dialog &&
      element.getClientRects().length > 0 &&
      getComputedStyle(element).visibility === "visible",
  );
  const tabStops = focusable.filter((element) => {
    if (
      !(element instanceof HTMLInputElement) ||
      element.type !== "radio" ||
      !element.name
    )
      return true;
    return !focusable.some(
      (other) =>
        other instanceof HTMLInputElement &&
        other.type === "radio" &&
        other.name === element.name &&
        other.form === element.form &&
        other.checked &&
        other !== element,
    );
  });
  const first = tabStops[0];
  const last = tabStops.at(-1);
  const current = event.target;
  const boundary = event.shiftKey ? first : last;
  const outside = event.shiftKey
    ? Node.DOCUMENT_POSITION_FOLLOWING
    : Node.DOCUMENT_POSITION_PRECEDING;
  if (
    !boundary ||
    current === boundary ||
    (current.compareDocumentPosition(boundary) & outside) !== 0
  ) {
    event.preventDefault();
    (event.shiftKey ? last : first)?.focus();
  }
}

export type DialogHandle = {
  /** Completes a programmatic close even while dismissal is disabled for a save. */
  close: (afterClose?: () => void) => void;
};

const DialogDismissContext = createContext<{
  dismiss: () => void;
  disabled: boolean;
} | null>(null);

export function DialogCancel({ children }: { children: ReactNode }) {
  const dialog = useContext(DialogDismissContext);
  return (
    <Button
      variant="secondary"
      disabled={dialog?.disabled}
      onClick={dialog?.dismiss}
    >
      {children}
    </Button>
  );
}

export function Dialog({
  ref: handle,
  canClose,
  title,
  closeLabel,
  focusKey,
  closeDisabled = false,
  onClose,
  children,
}: {
  ref?: Ref<DialogHandle>;
  canClose?: () => boolean;
  title: string;
  closeLabel: string;
  focusKey?: string;
  closeDisabled?: boolean;
  onClose: () => void;
  children: ReactNode;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  const heading = useRef<HTMLHeadingElement>(null);
  const body = useRef<HTMLDivElement>(null);
  const closeButton = useRef<HTMLButtonElement>(null);
  const [closing, setClosing] = useState(false);
  const completion = useRef<(() => void) | null>(null);
  const timer = useRef<number | undefined>(undefined);

  function finishClose() {
    const callback = completion.current;
    if (!callback) return;
    window.clearTimeout(timer.current);
    completion.current = null;
    callback();
  }

  function close(afterClose = onClose) {
    if (completion.current || closing) return;
    if (
      !window.matchMedia?.("(prefers-reduced-motion: no-preference)").matches
    ) {
      afterClose();
      return;
    }
    completion.current = afterClose;
    setClosing(true);
    // The CSS exit lasts 200 ms. Keep a fallback for interrupted animations.
    timer.current = window.setTimeout(finishClose, 250);
  }

  useImperativeHandle(handle, () => ({ close }));

  function dismiss() {
    if (!closeDisabled && (canClose?.() ?? true)) close();
  }
  useEffect(() => {
    const dialog = ref.current;
    const opener = document.activeElement;
    dialog?.showModal();
    // Preserve the initial focus in the content when the new header button
    // would otherwise receive the browser's automatic focus.
    if (
      document.activeElement === closeButton.current &&
      !heading.current?.hasAttribute("tabindex")
    ) {
      for (const element of body.current?.querySelectorAll<HTMLElement>(
        dialogFocusSelector,
      ) ?? []) {
        if (
          element.tabIndex < 0 ||
          element.matches(":disabled") ||
          element.closest("[inert]") ||
          element.closest("dialog") !== dialog
        )
          continue;
        element.focus({ preventScroll: true });
        if (document.activeElement === element) break;
      }
    }
    return () => {
      window.clearTimeout(timer.current);
      completion.current = null;
      dialog?.close();
      if (opener instanceof HTMLElement && opener.isConnected) opener.focus();
    };
  }, []);
  useEffect(() => {
    if (focusKey) heading.current?.focus({ preventScroll: true });
  }, [focusKey]);
  return (
    <dialog
      className="ui-dialog"
      ref={ref}
      aria-labelledby={titleId}
      data-closing={closing || undefined}
      onAnimationEnd={(event) => {
        if (
          event.target === event.currentTarget &&
          event.animationName === "ui-dialog-exit"
        ) {
          finishClose();
        }
      }}
      onClickCapture={(event) => {
        if (!closing) return;
        event.preventDefault();
        event.stopPropagation();
      }}
      onSubmitCapture={(event) => {
        if (!closing) return;
        event.preventDefault();
        event.stopPropagation();
      }}
      onKeyDown={keepDialogFocus}
      onCancel={(event) => {
        // React propagates cancel through nested dialogs, unlike the native event.
        event.stopPropagation();
        event.preventDefault();
        dismiss();
      }}
    >
      <div className="ui-dialog__scroll">
        <div className="ui-dialog__header">
          <h2 id={titleId} tabIndex={focusKey ? -1 : undefined} ref={heading}>
            {title}
          </h2>
          <button
            type="button"
            className="ui-dialog__close"
            ref={closeButton}
            onClick={dismiss}
            disabled={closeDisabled}
            aria-label={closeLabel}
          >
            <Icon name="close" />
          </button>
        </div>
        <DialogDismissContext.Provider
          value={{ dismiss, disabled: closeDisabled }}
        >
          <div className="ui-dialog__body" ref={body}>
            <LoadingContext.Provider value={null}>
              {children}
            </LoadingContext.Provider>
          </div>
        </DialogDismissContext.Provider>
      </div>
    </dialog>
  );
}

export function SkipLink({ label }: { label: string }) {
  return (
    <a
      className="ui-skip"
      href="#main-content"
      onClick={(event) => {
        const main = document.getElementById("main-content");
        if (!main) return;
        event.preventDefault();
        main.focus();
      }}
    >
      {label}
    </a>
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
      <SkipLink label={skipLabel} />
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
