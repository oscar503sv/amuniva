import { Button, Card, Icon, LoadingState } from "@amuniva/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useEffect, useEffectEvent, useId, useRef, useState } from "react";
import { PageHeader } from "../layout/page-header";
import { labels } from "../lib/catalogs/plans";
import { plusLabels } from "../lib/catalogs/plus";
import { checkout, confirmPayment } from "../lib/commands/plus";
import { useI18n } from "../lib/i18n";
import { moneyStringToMinor } from "../lib/money";
import { useMoneyFormat } from "../lib/privacy";
import { allPlansKey, useSpacePlan } from "../lib/queries/plan";
import { plusQuery } from "../lib/queries/plus";
import { usePersonalSpace } from "../lib/queries/spaces";
import { RequestError } from "../lib/request-error";
import { useRetryWait, RetryWait } from "../lib/retry-wait";
import { useWriteMutation } from "../lib/use-write-mutation";
import { PlusGarden } from "./plus-garden";
import {
  PlusBenefits,
  PlusStatus,
  plusDate,
  type PlusSummary,
} from "./plus-summary";
import styles from "./plus.css?url";

type PlanProps = { data: PlusSummary; date: (text: string) => string };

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
  const query = useQuery(plusQuery);
  const confirmation = useWriteMutation({
    mutationFn: () => confirmPayment(raw ?? ""),
    retry: false,
    gcTime: 0,
    onSuccess: async () => {
      // A first summary request may still be in flight with pre-payment data.
      await client.cancelQueries({ queryKey: plusQuery.queryKey });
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
  const date = plusDate(locale, timeZone);
  const confirmed = status === "CONFIRMED";
  return (
    <div className="plus-page">
      <link rel="stylesheet" href={styles} precedence="plus" />
      <PageHeader back="profile" actions={null}>
        {t.plusPlan}
      </PageHeader>
      {raw && (
        <div role="status">
          {confirmed ? (
            <section className="plus-current">
              <div>
                <h2>{copy.CONFIRMED}</h2>
                {data?.paid && (
                  <p>
                    <strong>{copy.active}</strong> · {copy.expiry}{" "}
                    {date(data.paid)}
                  </p>
                )}
                <Link className="ui-button ui-button--secondary" to="/app">
                  <span className="ui-button__label">
                    <Icon name="home" />
                    {t.home}
                  </span>
                </Link>
              </div>
              <PlusGarden />
            </section>
          ) : (
            <Card>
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
        </div>
      )}
      {query.isError ? (
        <RequestError error={query.error} onRetry={query.refetch} />
      ) : !data ? (
        <LoadingState layout="page" label={t.loading} />
      ) : (
        <>
          {!raw && <PlanOverview data={data} date={date} />}
          <PurchaseHistory data={data} date={date} />
        </>
      )}
    </div>
  );
}

function PlanOverview({ data, date }: PlanProps) {
  const { locale } = useI18n();
  const copy = plusLabels[locale];
  const free = data.plan === "FREE";
  const renewable = !!data.paid && !data.indefinite;
  const expandable = renewable && !data.notice;
  const [expanded, setExpanded] = useState(false);
  const panel = useId();
  const selected = useRef<HTMLInputElement>(null);
  const client = useQueryClient();
  const [term, setTerm] = useState<"MONTH" | "YEAR">("MONTH");
  const retry = useRetryWait();
  const buy = useWriteMutation({
    mutationFn: () => checkout(client, term),
    retry: false,
    onSuccess: ({ url }) => window.location.assign(url),
    onError: retry.block,
  });
  const disabled = buy.isPending || retry.blocked;
  useEffect(() => {
    if (expanded) selected.current?.focus();
  }, [expanded]);

  return (
    <>
      <section className="plus-current">
        <div>
          <h2>
            {free
              ? copy.headline
              : data.notice === "GRACE"
                ? copy.renew
                : copy.active}
          </h2>
          <PlusStatus data={data} date={date} />
          <p>{free ? copy.covers : data.paid ? copy.covered : copy.personal}</p>
        </div>
        <PlusGarden />
      </section>
      {free ? (
        <Comparison />
      ) : (
        <Card className="plus-included">
          <h2>{copy.activeBenefits}</h2>
          <PlusBenefits personalOnly={!data.paid} />
          {expandable && (
            <Button
              variant="secondary"
              icon={expanded ? "chevronDown" : "plus"}
              disabled={buy.isPending}
              aria-expanded={expanded}
              aria-controls={panel}
              onClick={() => setExpanded(!expanded)}
            >
              {expanded ? copy.hide : copy.add}
            </Button>
          )}
        </Card>
      )}
      {!data.indefinite && (
        <div id={panel} hidden={expandable && !expanded}>
          {(!expandable || expanded) && (
            <Card className="plus-checkout">
              {data.gift && (
                <p>
                  {copy.overlap} {date(data.gift)}.{" "}
                  {data.paid ? copy.extend : copy.today}
                </p>
              )}
              {renewable && (
                <p>
                  {data.notice === "GRACE" ? copy.graceRenewal : copy.extra}
                </p>
              )}
              <fieldset disabled={disabled}>
                <legend>
                  {renewable && data.notice ? copy.renew : copy.choice}
                </legend>
                <div className="plus-options">
                  {(["MONTH", "YEAR"] as const).map((option) => (
                    <label key={option}>
                      <input
                        type="radio"
                        name="term"
                        ref={term === option ? selected : undefined}
                        checked={term === option}
                        onChange={() => {
                          buy.reset();
                          setTerm(option);
                        }}
                      />
                      <TermPrice data={data} option={option} />
                    </label>
                  ))}
                </div>
              </fieldset>
              <div className="plus-terms">
                <strong>
                  <Icon name="check" />
                  {copy.renewal}
                </strong>
                <p>{copy.details}</p>
                <p>{copy.refund}</p>
              </div>
              <div className="plus-payment">
                <p>
                  <Icon name="lock" />
                  {copy.secure}
                </p>
                {buy.isError && !retry.wait && (
                  <RequestError
                    error={buy.error}
                    onRetry={() => buy.mutate()}
                  />
                )}
                {retry.wait && <RetryWait wait={retry.wait} />}
                {buy.isPending && <p role="status">{copy.preparing}</p>}
                <Button
                  icon="card"
                  busy={buy.isPending}
                  disabled={disabled}
                  onClick={() => {
                    retry.clear();
                    buy.mutate();
                  }}
                >
                  {data.notice ? copy.renewPay : copy.pay}
                </Button>
              </div>
            </Card>
          )}
        </div>
      )}
    </>
  );
}

function TermPrice({
  data,
  option,
}: {
  data: PlusSummary;
  option: "MONTH" | "YEAR";
}) {
  const { locale } = useI18n();
  const copy = plusLabels[locale];
  const { renderMoney } = useMoneyFormat();
  const monthly = BigInt(moneyStringToMinor(data.monthly));
  const annual = BigInt(moneyStringToMinor(data.annual));
  const saving = monthly * 12n - annual;
  // Round the equivalent to the nearest cent, but compare the exact totals.
  const equivalent = (annual + 6n) / 12n;
  return (
    <span>
      <b>{copy[option]}</b>
      <strong>
        {renderMoney(String(option === "MONTH" ? monthly : annual), locale)}
      </strong>
      {option === "YEAR" && (
        <>
          <span>
            {copy.approx} {renderMoney(String(equivalent), locale)}{" "}
            {copy.perMonth}
          </span>
          {saving > 0n && (
            <span className="plus-saving">
              {copy.save} {renderMoney(String(saving), locale)} {copy.compared}
            </span>
          )}
        </>
      )}
    </span>
  );
}

function Comparison() {
  const { locale } = useI18n();
  const copy = plusLabels[locale];
  const plan = labels[locale];
  const personal = usePersonalSpace();
  const current = useSpacePlan(personal.data?.id);
  if (current?.name !== "FREE")
    return (
      <Card>
        <PlusBenefits />
      </Card>
    );
  // The personal endpoint has no household row. ADR-071 sets the two household limits.
  return (
    <Card className="plus-comparison">
      <table>
        <caption>{copy.compare}</caption>
        <thead>
          <tr>
            <th scope="col">{copy.feature}</th>
            <th scope="col">{plan.FREE}</th>
            <th scope="col">{plan.PLUS}</th>
          </tr>
        </thead>
        <tbody>
          {current.usage.map(({ resource, limit }) => (
            <tr key={resource}>
              <th scope="row">{plan[resource]}</th>
              <td>{limit ?? plan.unlimited}</td>
              <td>{plan.unlimited}</td>
            </tr>
          ))}
          <tr>
            <th scope="row">{copy.members}</th>
            <td>2</td>
            <td>6</td>
          </tr>
        </tbody>
      </table>
    </Card>
  );
}

function PurchaseHistory({ data, date }: PlanProps) {
  const { locale } = useI18n();
  const copy = plusLabels[locale];
  const { renderMoney } = useMoneyFormat();
  return (
    <Card className="plus-history">
      <h2>{copy.history}</h2>
      {!data.history.length ? (
        <p>{copy.empty}</p>
      ) : (
        <ul>
          {data.history.map((item, i) => (
            <li key={item.recorded + i}>
              <div>
                <strong>
                  {copy[item.term]} ·{" "}
                  {renderMoney(moneyStringToMinor(item.amount), locale)}
                </strong>
                <b data-state={item.state}>{copy[item.state]}</b>
              </div>
              <span>
                {item.state === "REVIEW" ? copy.recorded : copy.paidOn}{" "}
                {date(item.recorded)}
              </span>
              {item.start && item.end && (
                <span>{copy.coverage(date(item.start), date(item.end))}</span>
              )}
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}
