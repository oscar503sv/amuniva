import { Alert, Button, Dialog, LoadingState } from "@amuniva/ui";
import type { ComponentProps, ReactNode } from "react";
import { useI18n } from "../lib/i18n";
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
        <QueryState query={space} />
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
}: {
  query: { isPending: boolean; isError: boolean; refetch: () => unknown };
}) {
  const { t } = useI18n();
  if (query.isPending) return <LoadingState label={t.loading} />;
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

export function FinanceDialog(
  props: Omit<ComponentProps<typeof Dialog>, "closeLabel">,
) {
  const { t } = useI18n();
  return <Dialog {...props} closeLabel={t.close} />;
}
