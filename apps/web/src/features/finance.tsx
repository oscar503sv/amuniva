import { Alert, Button, Dialog, Skeleton } from "@amuniva/ui";
import { useEffect, useRef } from "react";
import type { ComponentProps, ReactNode } from "react";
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
      <div role="status" className="loading-card">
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

export function FinanceDialog(
  props: Omit<ComponentProps<typeof Dialog>, "closeLabel">,
) {
  const { t } = useI18n();
  return <Dialog {...props} closeLabel={t.close} />;
}
