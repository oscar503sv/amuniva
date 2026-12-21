import { Alert, Dialog, DialogCancel, LoadingState } from "@amuniva/ui";
import type { LoadingLayout } from "@amuniva/ui";
import type { BackDestination } from "../layout/back-link";
import { PageHeader } from "../layout/page-header";
import { PrivateMovementNotice } from "../layout/private-movement-notice";
import type { ComponentProps, ReactNode } from "react";
import { useI18n } from "../lib/i18n";
import { RequestError } from "../lib/request-error";
import type { Message } from "../lib/messages";
import { usePersonalSpace } from "../lib/queries/spaces";

export function PersonalSpace({
  children,
  fallback,
}: {
  children: (spaceId: string, currency: string) => ReactNode;
  fallback?: ReactNode;
}) {
  const space = usePersonalSpace();
  const { t } = useI18n();
  if (space.isPending || space.isError)
    return (
      <>
        {fallback}
        <QueryState query={space} layout="page" />
      </>
    );
  if (!space.data)
    return (
      <>
        {fallback}
        <Alert>{t.noPersonalSpace}</Alert>
      </>
    );
  return children(space.data.id, space.data.currencyCode);
}

export function QueryState({
  query,
  loadingLabel,
  layout,
  fallback,
  refetch = query.refetch,
}: {
  query: {
    isPending: boolean;
    isError: boolean;
    isFetching?: boolean;
    error?: unknown;
    refetch: () => unknown;
  };
  loadingLabel?: string;
  layout?: LoadingLayout;
  fallback?: Message;
  refetch?: () => unknown;
}) {
  const { t } = useI18n();
  if (query.isPending)
    return <LoadingState layout={layout} label={loadingLabel ?? t.loading} />;
  if (!query.isError) return null;
  return (
    <RequestError
      error={query.error}
      fallback={fallback}
      busy={query.isFetching}
      onRetry={refetch}
    />
  );
}

export function ResourceNotFound({ back }: { back: BackDestination }) {
  const { t } = useI18n();
  return (
    <>
      <PageHeader back={back} actions={null}>
        {t.notFound}
      </PageHeader>
      <p>{t.resourceMissing}</p>
    </>
  );
}

export function FinanceDialog({
  privateMovement,
  children,
  ...props
}: Omit<ComponentProps<typeof Dialog>, "closeLabel"> & {
  // Dialogs that register or change a movement state that it is private.
  privateMovement?: boolean;
}) {
  const { t } = useI18n();
  return (
    <Dialog {...props} closeLabel={t.close}>
      {privateMovement && <PrivateMovementNotice />}
      {children}
    </Dialog>
  );
}

export function FinanceDialogCancel() {
  const { t } = useI18n();
  return <DialogCancel>{t.cancel}</DialogCancel>;
}

export function FinanceDialogActions({ children }: { children: ReactNode }) {
  return (
    <div className="finance-dialog-actions">
      <FinanceDialogCancel />
      {children}
    </div>
  );
}
