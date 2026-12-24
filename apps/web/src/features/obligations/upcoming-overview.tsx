import type { ApiSchemas } from "@amuniva/api-client";
import { Card, EmptyState, Icon } from "@amuniva/ui";
import { Link } from "@tanstack/react-router";
import { useMoneyFormat } from "../../lib/privacy";
import { useI18n } from "../../lib/i18n";
import { useOccurrences, useObligations } from "../../lib/queries/obligations";
import { useReminders } from "../../lib/queries/reminders";
import { QueryState } from "../finance";
import { moneyStringToMinor } from "../../lib/money";
import { todayInTimeZone } from "../../lib/effective-date";
import { addDays, formatCivilDate } from "../../lib/obligation-dates";
import { STATUS_MESSAGES } from "./status";
import { paymentDestination, PaymentIdentity } from "./payment-identity";

export function UpcomingPaymentsOverview({
  spaceId,
  accounts,
  timeZone,
  currency,
  remindersEnabled,
  hideEmpty,
}: {
  spaceId: string;
  accounts: ApiSchemas["Account"][];
  timeZone: string;
  currency: string;
  remindersEnabled: boolean;
  hideEmpty: boolean;
}) {
  const { t, locale } = useI18n();
  const { renderMoney } = useMoneyFormat();
  const today = todayInTimeZone(timeZone);
  const occurrences = useOccurrences(spaceId, {
    from: today,
    to: addDays(today, 90),
    status: "PENDING",
  });
  const obligations = useObligations(spaceId);
  const reminders = useReminders(spaceId, remindersEnabled);
  const items = (
    occurrences.data?.pages.flatMap((page) => page.occurrences) ?? []
  ).slice(0, 3);
  const obligationMap = new Map(
    (obligations.data?.pages.flatMap((page) => page.obligations) ?? []).map(
      (obligation) => [obligation.id, obligation],
    ),
  );
  const reminderIds = new Set(
    (reminders.data?.pages ?? []).flatMap((page) =>
      page.reminders.map((reminder) => reminder.occurrenceId),
    ),
  );
  if (hideEmpty && !items.length && !occurrences.isError && !reminders.isError)
    return null;
  return (
    <Card>
      <section className="payments-overview">
        <h3>{t.paymentsUpcomingTab}</h3>
        <QueryState query={occurrences} layout="list" />
        {occurrences.isSuccess && items.length > 0 && (
          <QueryState query={obligations} layout="list" />
        )}
        {occurrences.isSuccess && items.length === 0 && (
          <EmptyState icon="calendar" title={t.paymentsOverviewEmpty} />
        )}
        {remindersEnabled && reminders.isError && (
          <QueryState query={reminders} />
        )}
        {occurrences.isSuccess &&
          !obligations.isPending &&
          items.length > 0 && (
            <ul className="ui-list">
              {items.map((occurrence) => {
                const obligation = obligationMap.get(occurrence.obligationId);
                return (
                  <li key={occurrence.id} className="payments-overview__item">
                    <PaymentIdentity
                      account={paymentDestination(accounts, occurrence)}
                      name={obligation?.name ?? t.paymentsUnknownObligation}
                    >
                      {reminderIds.has(occurrence.id) && (
                        <span className="reminders-active-tag">
                          <Icon name="bell" />
                          {t.remindersActive}
                        </span>
                      )}
                      <small>
                        <time dateTime={occurrence.dueDate}>
                          {formatCivilDate(occurrence.dueDate, locale)}
                        </time>
                        {" · "}
                        {t[STATUS_MESSAGES[occurrence.status]]}
                      </small>
                    </PaymentIdentity>
                    <strong className="finance-money">
                      {renderMoney(
                        moneyStringToMinor(
                          occurrence.expectedAmount,
                          occurrence.currency,
                        ),
                        locale,
                        occurrence.currency ?? currency,
                      )}
                    </strong>
                  </li>
                );
              })}
            </ul>
          )}
        <Link
          className="budget-link"
          to="/app/payments"
          search={{
            tab: undefined,
            status: undefined,
            showClosed: undefined,
            from: undefined,
            to: undefined,
          }}
        >
          {t.paymentsViewAll}
          <Icon name="arrow" />
        </Link>
      </section>
    </Card>
  );
}
