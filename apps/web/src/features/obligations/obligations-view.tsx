import { paymentDestination, PaymentIdentity } from "./payment-identity";
import { useWriteMutation } from "../../lib/use-write-mutation";
import type { DialogHandle } from "@amuniva/ui";
import { ApiError } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { useQueryClient } from "@tanstack/react-query";
import { Alert, Button, EmptyState, Icon, LoadingState } from "@amuniva/ui";
import { useRef, useState } from "react";
import { useMoneyFormat } from "../../lib/privacy";
import { useI18n } from "../../lib/i18n";
import type { Message } from "../../lib/messages";
import type { Category } from "../../lib/queries/categories";
import type { Obligation } from "../../lib/queries/obligations";
import { RetryWait, useRetryWait } from "../../lib/retry-wait";
import { FinanceDialogActions, FinanceDialog } from "../finance";
import { moneyStringToMinor } from "../../lib/money";
import { todayInTimeZone } from "../../lib/effective-date";
import {
  archiveObligation,
  invalidateObligationFinance,
  obligationError,
  updateObligation,
} from "../../lib/commands/obligations";
import {
  formatCivilDate,
  nextOccurrenceDates,
  recurrenceLabel,
} from "../../lib/obligation-dates";
import { ObligationFormDialog } from "./obligation-form";
import { ObligationQueryError } from "./query-error";

type Account = ApiSchemas["Account"];
type ObligationsQuery = {
  isPending: boolean;
  isError: boolean;
  error: unknown;
  data:
    | { pages: Array<{ obligations: Obligation[]; nextCursor: string | null }> }
    | undefined;
  hasNextPage: boolean;
  isFetchingNextPage: boolean;
  fetchNextPage: () => unknown;
  refetch: () => unknown;
};

type ListCommand =
  | { kind: "status"; obligation: Obligation; status: "ACTIVE" | "PAUSED" }
  | { kind: "archive"; obligation: Obligation };

function actionError(error: unknown): Message {
  if (
    error instanceof ApiError &&
    error.status === 409 &&
    error.code === "OBLIGATION_STATE_CONFLICT"
  )
    return "obligationsStateConflict";
  return obligationError(error);
}

export function ObligationsView({
  spaceId,
  currency,
  timeZone,
  accounts,
  categories,
  query,
  creating,
  onCreatingChange,
  onAnnounce,
}: {
  spaceId: string;
  currency: string;
  timeZone: string;
  accounts: Account[];
  categories: Category[];
  query: ObligationsQuery;
  creating: boolean;
  onCreatingChange: (creating: boolean) => void;
  onAnnounce: (message: Message) => void;
}) {
  const { t, locale } = useI18n();
  const { renderMoney } = useMoneyFormat();
  const queryClient = useQueryClient();
  const retryWait = useRetryWait();
  const [editing, setEditing] = useState<Obligation>();
  const dialogRef = useRef<DialogHandle>(null);
  const [archiving, setArchiving] = useState<Obligation>();
  const [actionFailure, setActionFailure] = useState<Message>();
  const today = todayInTimeZone(timeZone);
  const obligations =
    query.data?.pages.flatMap((page) => page.obligations) ?? [];

  const mutation = useWriteMutation({
    mutationFn: async (command: ListCommand) => {
      if (command.kind === "archive") {
        await archiveObligation(spaceId, command.obligation.id);
      } else {
        await updateObligation(spaceId, command.obligation.id, {
          status: command.status,
        });
      }
    },
    retry: false,
  });

  async function runCommand(command: ListCommand) {
    if (mutation.isPending || retryWait.blocked) return;
    retryWait.clear();
    setActionFailure(undefined);
    try {
      await mutation.mutateAsync(command);
      await invalidateObligationFinance(queryClient, spaceId);
      if (command.kind === "archive") {
        dialogRef.current?.close(() => {
          setArchiving(undefined);
          onAnnounce("obligationsArchivedSuccess");
        });
      } else if (command.status === "PAUSED") {
        onAnnounce("obligationsPausedSuccess");
      } else {
        onAnnounce("obligationsResumedSuccess");
      }
    } catch (error) {
      retryWait.block(error);
      setActionFailure(actionError(error));
      if (
        error instanceof ApiError &&
        error.status === 409 &&
        error.code === "OBLIGATION_STATE_CONFLICT"
      ) {
        void invalidateObligationFinance(queryClient, spaceId);
      }
    }
  }

  const statusMessage = (status: Obligation["status"]): Message =>
    status === "ACTIVE"
      ? "obligationsStatusActive"
      : status === "PAUSED"
        ? "obligationsStatusPaused"
        : "obligationsStatusArchived";

  const statusIcon = (status: Obligation["status"]) =>
    status === "ACTIVE"
      ? ("check" as const)
      : status === "PAUSED"
        ? ("pause" as const)
        : ("archive" as const);

  function nextDue(obligation: Obligation): string {
    if (obligation.status === "PAUSED") return t.obligationsNextPaused;
    if (obligation.status === "ARCHIVED") return t.obligationsNextArchived;
    const dates = nextOccurrenceDates(
      obligation.recurrence,
      obligation.startDate,
      obligation.endDate,
      today,
      1,
    );
    return dates[0] ? formatCivilDate(dates[0], locale) : t.obligationsNextNone;
  }

  return (
    <section className="payments-section" aria-labelledby="obligations-heading">
      <div className="payments-section-heading">
        <h2 id="obligations-heading">{t.obligationsHeading}</h2>
        <Button icon="plus" onClick={() => onCreatingChange(true)}>
          {t.obligationsCreate}
        </Button>
      </div>
      {query.isPending ? (
        <LoadingState layout="list" label={t.loading} />
      ) : query.isError ? (
        <ObligationQueryError
          error={query.error}
          message="obligationsLoadError"
          onRetry={() => void query.refetch()}
        />
      ) : obligations.length === 0 ? (
        <EmptyState icon="payments">
          <h3>{t.obligationsEmpty}</h3>
          <p>{t.obligationsEmptyHint}</p>
          <Button icon="plus" onClick={() => onCreatingChange(true)}>
            {t.paymentsCreateFirst}
          </Button>
        </EmptyState>
      ) : (
        <>
          <Alert>
            {actionFailure && !retryWait.wait ? t[actionFailure] : undefined}
          </Alert>
          <RetryWait wait={retryWait.wait} />
          <ul className="payments-obligations-list">
            {obligations.map((obligation) => {
              const amount = renderMoney(
                moneyStringToMinor(
                  obligation.expectedAmount,
                  obligation.currency,
                ),
                locale,
                obligation.currency,
              );
              const label = recurrenceLabel(obligation.recurrence, locale, t);
              return (
                <li
                  key={obligation.id}
                  className="payments-obligation"
                  data-status={obligation.status}
                >
                  <div className="payments-obligation__main">
                    <div className="payments-obligation__title">
                      <PaymentIdentity
                        name={obligation.name}
                        account={paymentDestination(accounts, obligation)}
                      />
                      <span
                        className="payments-badge"
                        data-status={obligation.status}
                      >
                        <Icon name={statusIcon(obligation.status)} />
                        {t[statusMessage(obligation.status)]}
                      </span>
                    </div>
                    <p className="payments-obligation__rule">{label}</p>
                    <dl className="payments-obligation__facts">
                      <div>
                        <dt>{t.obligationsExpected}</dt>
                        <dd className="finance-money">{amount}</dd>
                      </div>
                      <div>
                        <dt>{t.obligationsNextDue}</dt>
                        <dd>{nextDue(obligation)}</dd>
                      </div>
                    </dl>
                  </div>
                  {obligation.status !== "ARCHIVED" && (
                    <div className="payments-obligation__actions">
                      <Button
                        variant="secondary"
                        icon="edit"
                        aria-label={`${t.obligationsEdit} · ${obligation.name}`}
                        disabled={mutation.isPending}
                        onClick={() => {
                          retryWait.clear();
                          setActionFailure(undefined);
                          setEditing(obligation);
                        }}
                      >
                        {t.obligationsEdit}
                      </Button>
                      <Button
                        variant="secondary"
                        busy={
                          mutation.isPending &&
                          mutation.variables?.obligation.id === obligation.id &&
                          mutation.variables.kind === "status"
                        }
                        disabled={mutation.isPending || retryWait.blocked}
                        icon={
                          obligation.status === "ACTIVE" ? "pause" : "resume"
                        }
                        aria-label={`${obligation.status === "ACTIVE" ? t.obligationsPause : t.obligationsResume} · ${obligation.name}`}
                        onClick={() =>
                          void runCommand({
                            kind: "status",
                            obligation,
                            status:
                              obligation.status === "ACTIVE"
                                ? "PAUSED"
                                : "ACTIVE",
                          })
                        }
                      >
                        {obligation.status === "ACTIVE"
                          ? t.obligationsPause
                          : t.obligationsResume}
                      </Button>
                      <Button
                        variant="quiet"
                        className="payments-archive-action"
                        icon="archive"
                        aria-label={`${t.obligationsArchive} · ${obligation.name}`}
                        disabled={mutation.isPending || retryWait.blocked}
                        onClick={() => {
                          retryWait.clear();
                          setActionFailure(undefined);
                          setArchiving(obligation);
                        }}
                      >
                        {t.obligationsArchive}
                      </Button>
                    </div>
                  )}
                </li>
              );
            })}
          </ul>
          {query.hasNextPage && (
            <div className="payments-load-more">
              <Button
                variant="secondary"
                busy={query.isFetchingNextPage}
                onClick={() => void query.fetchNextPage()}
              >
                {t.obligationsLoadMore}
              </Button>
            </div>
          )}
        </>
      )}
      {creating && (
        <ObligationFormDialog
          spaceId={spaceId}
          accounts={accounts}
          categories={categories}
          currency={currency}
          timeZone={timeZone}
          onClose={() => onCreatingChange(false)}
          onDone={(message) => {
            onCreatingChange(false);
            onAnnounce(message);
          }}
        />
      )}
      {editing && (
        <ObligationFormDialog
          spaceId={spaceId}
          obligation={editing}
          accounts={accounts}
          categories={categories}
          currency={currency}
          timeZone={timeZone}
          onClose={() => setEditing(undefined)}
          onDone={(message) => {
            setEditing(undefined);
            onAnnounce(message);
          }}
        />
      )}
      {archiving && (
        <FinanceDialog
          title={t.obligationsArchiveTitle}
          focusKey={t.obligationsArchiveTitle}
          ref={dialogRef}
          onClose={() => setArchiving(undefined)}
          closeDisabled={mutation.isPending}
        >
          <p>{t.obligationsArchiveHint}</p>
          <div className="payments-dialog-target planning-form">
            <PaymentIdentity
              name={archiving.name}
              account={paymentDestination(accounts, archiving)}
            />
          </div>
          <Alert>
            {actionFailure && !retryWait.wait ? t[actionFailure] : undefined}
          </Alert>
          <RetryWait wait={retryWait.wait} />
          <FinanceDialogActions>
            <Button
              variant="danger"
              busy={mutation.isPending}
              disabled={retryWait.blocked}
              onClick={() =>
                void runCommand({ kind: "archive", obligation: archiving })
              }
            >
              {t.obligationsArchive}
            </Button>
          </FinanceDialogActions>
        </FinanceDialog>
      )}
    </section>
  );
}
