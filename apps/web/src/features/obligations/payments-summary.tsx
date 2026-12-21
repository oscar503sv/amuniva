import { Icon, LoadingState } from "@amuniva/ui";
import { useMoneyFormat } from "../../lib/privacy";
import { useI18n } from "../../lib/i18n";
import type { useOccurrenceSummary } from "../../lib/queries/obligations";
import { ObligationQueryError } from "./query-error";
import "../../layout/finance-summary.css";

export function PaymentsSummary({
  query,
  currency,
  today,
}: {
  query: ReturnType<typeof useOccurrenceSummary>;
  currency: string;
  today: string;
}) {
  const { t, locale } = useI18n();
  const { renderMoney } = useMoneyFormat();
  if (query.isPending) {
    return (
      <section className="payments-summary" aria-label={t.paymentsSummaryLabel}>
        <LoadingState layout="summary" label={t.paymentsSummaryLoading} />
      </section>
    );
  }
  if (query.isError) {
    return (
      <ObligationQueryError
        error={query.error}
        message="paymentsSummaryError"
        onRetry={() => void query.refetch()}
      />
    );
  }
  const pending = query.data.month.reduce(
    (count, total) => count + total.pendingCount,
    0,
  );
  const overdue = query.data.overdueCount;
  const month = new Intl.DateTimeFormat(locale, {
    month: "long",
    year: "numeric",
    timeZone: "UTC",
  }).format(new Date(today));
  return (
    <section
      className="payments-summary summary-hero"
      aria-label={t.paymentsSummaryLabel}
    >
      <dl>
        <div className="payments-month">
          <dt>
            <Icon name="calendar" />
            {t.paymentsSummaryMonth}
          </dt>
          {query.data.month.length === 0 ? (
            <dd className="finance-money">
              {renderMoney("0", locale, currency)}
            </dd>
          ) : (
            query.data.month.map((total) => (
              <dd key={total.currency} className="finance-money">
                {renderMoney(total.pendingMinor, locale, total.currency)}
              </dd>
            ))
          )}

          <dd>
            <time dateTime={today.slice(0, 7)}>{month}</time>
          </dd>
        </div>
        <div className="payments-count">
          <dt>
            <Icon name="clock" />
            {t.paymentsMonthCount}
          </dt>
          <dd>{pending}</dd>
        </div>
        <div className="payments-count" data-late={overdue > 0 || undefined}>
          <dt>
            <Icon name={overdue > 0 ? "alert" : "check"} />
            {t.paymentsSummaryOverdue}
          </dt>
          <dd>{overdue}</dd>
        </div>
      </dl>
    </section>
  );
}
