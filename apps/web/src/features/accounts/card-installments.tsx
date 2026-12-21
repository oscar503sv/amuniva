import { Button, EmptyState, Icon } from "@amuniva/ui";
import type { ApiSchemas } from "@amuniva/api-client";
import { useI18n } from "../../lib/i18n";
import { useMoneyFormat } from "../../lib/privacy";
import { moneyStringToMinor } from "../../lib/money";
import { useInstallmentPurchases } from "../../lib/queries/installments";
import { formatCivilDate } from "../../lib/obligation-dates";
import { QueryState } from "../finance";
import "./card-installments.css";

type Account = ApiSchemas["Account"];

export function CardInstallmentsPanel({
  account,
  spaceId,
}: {
  account: Account;
  spaceId: string;
}) {
  const { t, locale } = useI18n();
  const { hidden, renderMoney } = useMoneyFormat();
  const query = useInstallmentPurchases(spaceId, account.id);
  const items =
    query.data?.pages.flatMap((page) => page.installmentPurchases ?? []) ?? [];
  const summary = account.installments;
  const currency = account.currency;
  const money = (decimal: string) =>
    renderMoney(moneyStringToMinor(decimal, currency), locale, currency);
  const progressLabel = (paid: number, count: number) =>
    t.cardInstallmentsProgress
      .replace("{paid}", String(paid))
      .replace("{count}", String(count));

  return (
    <section
      className="card-installments"
      aria-labelledby={`card-installments-${account.id}`}
    >
      <header className="card-installments__header">
        <h3 id={`card-installments-${account.id}`}>
          {t.cardInstallmentsTitle}
        </h3>
        <p className="card-installments__monthly">
          <span>{t.cardInstallmentsMonthly}</span>
          <strong>{summary ? money(summary.monthlyDue) : money("0.00")}</strong>
        </p>
      </header>
      <QueryState query={query} layout="list" />
      {query.isSuccess && items.length === 0 && (
        <EmptyState icon="card" title={t.cardInstallmentsEmpty} />
      )}
      {items.length > 0 && (
        <ul className="ui-list card-installments__list">
          {items.map((item) => {
            const progress = progressLabel(
              item.paidInstallments,
              item.installments,
            );
            return (
              <li key={item.transactionId} className="card-installments__item">
                <div className="card-installments__item-head">
                  <span className="card-installments__identity">
                    <strong>
                      {item.description ?? t.cardInstallmentsPurchase}
                    </strong>
                    <small>
                      {t.cardInstallmentsFirst}:{" "}
                      {formatCivilDate(item.firstInstallmentDate, locale)}
                      {!hidden && item.annualRate !== null
                        ? ` · ${t.cardInstallmentsRate}: ${item.annualRate}%`
                        : ""}
                    </small>
                  </span>
                  <strong className="finance-money">
                    {money(item.amount)}
                  </strong>
                </div>
                <div className="card-installments__progress">
                  <div className="card-installments__progress-label">
                    {!hidden && <span>{progress}</span>}
                    <span>
                      {t.cardInstallmentsPending}: {money(item.pendingAmount)}
                    </span>
                  </div>
                  {!hidden && (
                    <progress
                      max={item.installments}
                      value={item.paidInstallments}
                      aria-label={`${t.cardInstallmentsProgressLabel}: ${progress}`}
                      aria-valuetext={progress}
                    />
                  )}
                </div>
                <div className="card-installments__next">
                  {item.nextInstallmentDate && item.nextInstallmentAmount ? (
                    <>
                      <Icon name="calendar" />
                      <span>
                        {t.cardInstallmentsNext}:{" "}
                        {formatCivilDate(item.nextInstallmentDate, locale)} ·{" "}
                        {money(item.nextInstallmentAmount)}
                      </span>
                    </>
                  ) : (
                    <span>{t.cardInstallmentsNoNext}</span>
                  )}
                </div>
              </li>
            );
          })}
        </ul>
      )}
      {query.hasNextPage && (
        <Button
          variant="secondary"
          busy={query.isFetchingNextPage}
          onClick={() => void query.fetchNextPage()}
        >
          {t.cardInstallmentsLoadMore}
        </Button>
      )}
    </section>
  );
}
