import { allPlansKey } from "../lib/queries/plan";
import { Button, Card, LoadingState } from "@amuniva/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useEffectEvent, useState } from "react";
import { PageHeader } from "../layout/page-header";
import { plusLabels } from "../lib/catalogs/plus";
import { checkout, confirmPayment } from "../lib/commands/plus";
import { useI18n } from "../lib/i18n";
import { moneyStringToMinor } from "../lib/money";
import { useMoneyFormat } from "../lib/privacy";
import { plusQuery } from "../lib/queries/plus";
import { RequestError } from "../lib/request-error";
import { useRetryWait, RetryWait } from "../lib/retry-wait";
import { useWriteMutation } from "../lib/use-write-mutation";
import "./plus.css";

export function PlusPage({
  raw,
  timeZone,
}: {
  raw?: string;
  timeZone: string;
}) {
  const { locale, t } = useI18n();
  const copy = plusLabels[locale];
  const client = useQueryClient();
  const { renderMoney } = useMoneyFormat();
  const query = useQuery(plusQuery);
  const [term, setTerm] = useState<"MONTH" | "YEAR">("MONTH");
  const retry = useRetryWait();
  const buy = useWriteMutation({
    mutationFn: () => checkout(client, term),
    retry: false,
    onSuccess: ({ url }) => window.location.assign(url),
    onError: retry.block,
  });
  const confirmation = useWriteMutation({
    mutationFn: () => confirmPayment(raw ?? ""),
    retry: false,
    gcTime: 0,
    onSuccess: async () => {
      await Promise.all([
        client.invalidateQueries({ queryKey: plusQuery.queryKey }),
        client.invalidateQueries({ queryKey: allPlansKey }),
      ]);
    },
  });
  const verify = useEffectEvent(() => confirmation.mutate());
  useEffect(() => {
    if (raw) verify();
  }, [raw]);
  const data = query.data;
  const status = confirmation.data?.status;
  const date = (text: string) =>
    new Intl.DateTimeFormat(locale, {
      dateStyle: "medium",
      timeStyle: "short",
      timeZone,
      hourCycle: "h23",
    }).format(new Date(text));
  const disabled = buy.isPending || retry.blocked;
  return (
    <div className="plus-page">
      <PageHeader back="profile" actions={null}>
        {t.plusPlan}
      </PageHeader>
      {raw && (
        <Card>
          <div role="status">
            {confirmation.isError ? (
              <RequestError
                error={confirmation.error}
                onRetry={() => confirmation.mutate()}
              />
            ) : status ? (
              copy[status]
            ) : (
              copy.confirming
            )}
          </div>
          {status === "PENDING" && (
            <Button
              disabled={confirmation.isPending}
              onClick={() => confirmation.mutate()}
            >
              {t.retry}
            </Button>
          )}
        </Card>
      )}
      {query.isError ? (
        <RequestError error={query.error} onRetry={query.refetch} />
      ) : !data ? (
        <LoadingState layout="page" label={t.loading} />
      ) : (
        <>
          <section className="plus-current">
            <h2>
              {copy.current} · {copy[data.plan]}
            </h2>
            {data.indefinite && <p>{copy.unlimited}</p>}
            {data.gift && (
              <p>
                {copy.gift} {date(data.gift)}
              </p>
            )}
            {data.paid && (
              <p>
                {copy.expiry} · {date(data.paid)}
              </p>
            )}
            {data.grace && (
              <p>
                {copy.grace} {date(data.grace)}
              </p>
            )}
            <p>{copy.covers}</p>
          </section>
          {!data.indefinite && (!raw || status === "CONFIRMED") && (
            <Card>
              {data.gift && (
                <p>
                  {copy.overlap} {date(data.gift)}.{" "}
                  {data.paid && data.notice !== "GRACE"
                    ? copy.extend
                    : copy.today}
                </p>
              )}
              <fieldset disabled={disabled}>
                <legend>{copy.choice}</legend>
                <div className="plus-options">
                  {(["MONTH", "YEAR"] as const).map((option) => (
                    <label key={option}>
                      <input
                        type="radio"
                        name="term"
                        checked={term === option}
                        onChange={() => {
                          buy.reset();
                          setTerm(option);
                        }}
                      />
                      {copy[option]}
                      <strong>
                        {renderMoney(
                          moneyStringToMinor(
                            option === "MONTH" ? data.monthly : data.annual,
                          ),
                          locale,
                        )}
                      </strong>
                    </label>
                  ))}
                </div>
              </fieldset>
              <p>
                <strong>{copy.renewal}</strong>
              </p>
              <p>{copy.details}</p>
              <p>{copy.refund}</p>
              {buy.isError && !retry.wait && (
                <RequestError error={buy.error} onRetry={() => buy.mutate()} />
              )}
              <RetryWait wait={retry.wait} />
              {buy.isPending && <p role="status">{copy.preparing}</p>}
              <Button
                busy={buy.isPending}
                disabled={disabled}
                onClick={() => {
                  retry.clear();
                  buy.mutate();
                }}
              >
                {copy.pay}
              </Button>
            </Card>
          )}
          <Card>
            <h2>{copy.history}</h2>
            {!data.history.length ? (
              <p>{copy.empty}</p>
            ) : (
              <ul>
                {data.history.map((item, i) => (
                  <li key={item.recorded + i}>
                    <strong>
                      {copy[item.term]} ·{" "}
                      {renderMoney(moneyStringToMinor(item.amount), locale)} ·{" "}
                      {copy[item.state]}
                    </strong>
                    <span>{date(item.recorded)}</span>
                    {item.start && item.end && (
                      <span>
                        {date(item.start)} – {date(item.end)}
                      </span>
                    )}
                  </li>
                ))}
              </ul>
            )}
          </Card>
        </>
      )}
    </div>
  );
}
