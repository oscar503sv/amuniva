import { Alert, Button, Skeleton } from "@amuniva/ui";
import { useEffect, useId, useRef } from "react";
import type { ReactNode } from "react";
import { useI18n } from "../lib/i18n";
import { usePersonalSpace } from "../lib/queries/spaces";

export function PersonalSpace({
  children,
}: {
  children: (spaceId: string, currency: string) => ReactNode;
}) {
  const space = usePersonalSpace();
  const { t } = useI18n();
  if (space.isPending || space.isError) return <QueryState query={space} />;
  if (!space.data) return <Alert>{t.noPersonalSpace}</Alert>;
  return children(space.data.id, space.data.currencyCode);
}

export function QueryState({
  query,
}: {
  query: { isPending: boolean; isError: boolean; refetch: () => unknown };
}) {
  const { t } = useI18n();
  if (query.isPending)
    return (
      <div role="status">
        {t.loading}
        <Skeleton />
        <Skeleton />
      </div>
    );
  if (!query.isError) return null;
  return (
    <>
      <Alert>{t.genericError}</Alert>
      <Button variant="secondary" onClick={() => void query.refetch()}>
        {t.retry}
      </Button>
    </>
  );
}

export function FinanceHeading({ children }: { children: ReactNode }) {
  const ref = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    ref.current?.focus({ preventScroll: true });
  }, []);
  return (
    <h1 tabIndex={-1} ref={ref}>
      {children}
    </h1>
  );
}

export function FinanceDialog({
  title,
  focusKey,
  closeDisabled = false,
  onClose,
  children,
}: {
  title: string;
  focusKey?: string;
  closeDisabled?: boolean;
  onClose: () => void;
  children: ReactNode;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  const heading = useRef<HTMLHeadingElement>(null);
  const { t } = useI18n();
  useEffect(() => {
    const dialog = ref.current;
    const opener = document.activeElement;
    dialog?.showModal();
    return () => {
      dialog?.close();
      if (opener instanceof HTMLElement && opener.isConnected) opener.focus();
    };
  }, []);
  useEffect(() => {
    if (focusKey) heading.current?.focus({ preventScroll: true });
  }, [focusKey]);
  return (
    <dialog
      className="finance-dialog"
      ref={ref}
      aria-labelledby={titleId}
      onCancel={(event) => {
        event.preventDefault();
        if (!closeDisabled) onClose();
      }}
    >
      <h2 id={titleId} tabIndex={-1} ref={heading}>
        {title}
      </h2>
      {children}
      <Button variant="secondary" onClick={onClose} disabled={closeDisabled}>
        {t.close}
      </Button>
    </dialog>
  );
}
