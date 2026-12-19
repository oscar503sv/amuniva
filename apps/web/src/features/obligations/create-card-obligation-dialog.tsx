import { Alert, Button, LoadingState } from "@amuniva/ui";
import type { ApiSchemas } from "@amuniva/api-client";
import { useCategories } from "../../lib/queries/categories";
import { useAccounts } from "../../lib/queries/accounts";
import { useI18n } from "../../lib/i18n";
import type { Message } from "../../lib/messages";
import { FinanceDialog } from "../finance";
import { ObligationFormDialog } from "./obligation-form";

type Account = ApiSchemas["Account"];

// Mounted only when opening the form so the supporting queries are fetched on
// demand from the card detail.
export function CreateCardObligationDialog({
  spaceId,
  account,
  timeZone,
  onClose,
  onDone,
}: {
  spaceId: string;
  account: Account;
  timeZone: string;
  onClose: () => void;
  onDone: (message: Message) => void;
}) {
  const { t } = useI18n();
  const accountsQuery = useAccounts(spaceId, "ALL");
  const categoriesQuery = useCategories(spaceId, "EXPENSE");
  const title = t.obligationsCreate;

  if (accountsQuery.isPending || categoriesQuery.isPending) {
    return (
      <FinanceDialog title={title} focusKey={title} onClose={onClose}>
        <LoadingState label={t.loading} />
      </FinanceDialog>
    );
  }
  if (accountsQuery.isError || categoriesQuery.isError) {
    return (
      <FinanceDialog title={title} focusKey={title} onClose={onClose}>
        <Alert>{t.obligationsLoadError}</Alert>
        <Button
          variant="secondary"
          onClick={() => {
            if (accountsQuery.isError) void accountsQuery.refetch();
            if (categoriesQuery.isError) void categoriesQuery.refetch();
          }}
        >
          {t.retry}
        </Button>
      </FinanceDialog>
    );
  }
  return (
    <ObligationFormDialog
      spaceId={spaceId}
      accounts={accountsQuery.data ?? []}
      categories={categoriesQuery.data ?? []}
      currency={account.currency}
      timeZone={timeZone}
      defaultCardAccountId={account.id}
      defaultDayOfMonth={account.creditCard?.paymentDueDay ?? undefined}
      onClose={onClose}
      onDone={onDone}
    />
  );
}
