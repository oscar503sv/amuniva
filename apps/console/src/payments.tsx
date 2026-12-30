import { Button, EmptyState, Field, LoadingState, Select } from "@amuniva/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  Link,
  useLocation,
  useParams,
  useSearch,
} from "@tanstack/react-router";
import { useState } from "react";
import type { ApiSchemas } from "@amuniva/api-client";
import { BackLink, State } from "./common";
import { useRecord } from "./linked";
import { paymentsCopy } from "./lib/catalogs/payments";
import { refund } from "./lib/commands/payments";
import { uuid } from "./lib/filters";
import { useI18n, useTitle } from "./lib/i18n";
import { useMoneyFormat } from "./lib/money";
import { me, operations } from "./lib/queries";
import { payment, payments } from "./lib/queries/payments";
import { ReadError, RequestError } from "./lib/request-error";
import { RetryWait } from "./lib/retry-wait";
import { useCommand } from "./lib/use-command";

type Filter = ApiSchemas["ConsolePaymentFilter"];
type Item = ApiSchemas["ConsolePayment"];
type Preview = NonNullable<Item["preview"]>;
type Money = ReturnType<typeof useMoneyFormat>;
const statuses = ["PAID", "REVIEW", "REFUNDED"] as const;
const modes = ["TEST", "LIVE"] as const;
const reasons = ["REQUEST", "DUPLICATE", "ERROR"] as const;

declare module "@tanstack/react-router" {
  interface HistoryState {
    paymentUser?: string;
    amountsHidden?: boolean;
  }
}

function useCopy() {
  const { locale } = useI18n();
  return paymentsCopy[locale];
}
function DateValue({ at }: { at: string }) {
  const { locale } = useI18n();
  return (
    <time dateTime={at}>
      {new Date(at).toLocaleString(locale, {
        dateStyle: "medium",
        timeStyle: "short",
        timeZone: "UTC",
      })}{" "}
      {paymentsCopy[locale].utc}
    </time>
  );
}
function AmountToggle({ money }: { money: Money }) {
  const copy = useCopy();
  return (
    <Button variant="quiet" onClick={money.toggle}>
      {money.hidden ? copy.show : copy.hidden}
    </Button>
  );
}

export function Payments() {
  const { paymentId } = useParams({ strict: false });
  const { status } = useSearch({ strict: false });
  const { paymentUser, amountsHidden } = useLocation({
    select: (l) => l.state,
  });
  const money = useMoneyFormat(amountsHidden);
  const filter: Filter = {
    status: statuses.find((s) => s === status),
    userId: paymentUser && uuid.test(paymentUser) ? paymentUser : undefined,
  };
  const copy = useCopy();
  useTitle(paymentId ? copy.detail : copy.title);
  return paymentId ? (
    <PaymentDetail
      key={paymentId}
      id={paymentId}
      initial={filter}
      money={money}
    />
  ) : (
    <PaymentList key={JSON.stringify(filter)} initial={filter} money={money} />
  );
}

function PaymentList({ initial, money }: { initial: Filter; money: Money }) {
  const { t } = useI18n();
  const copy = useCopy();
  const [filter, setFilter] = useState(initial);
  const [problem, setProblem] = useState<"invalid" | "range">();
  const query = useQuery(payments(filter));
  const full = useQueryClient()
    .getQueryData(me.queryKey)
    ?.permissions.includes("payments.refund");
  return (
    <>
      <BackLink destination="/" />
      <div className="heading">
        <h1>{copy.title}</h1>
        {full && <AmountToggle money={money} />}
      </div>
      <section>
        {initial.userId && (
          <p>
            {copy.customer} · {initial.userId}{" "}
            <Link to="/payments">{copy.all}</Link>
          </p>
        )}
        <form
          className="payment-filters"
          onSubmit={(e) => {
            e.preventDefault();
            const data = new FormData(e.currentTarget);
            const transaction =
              String(data.get("transaction")).trim() || undefined;
            const from = String(data.get("from")) || undefined;
            const to = String(data.get("to")) || undefined;
            if (transaction && !uuid.test(transaction)) {
              setProblem("invalid");
              return;
            }
            if (from && to && from > to) {
              setProblem("range");
              return;
            }
            setProblem(undefined);
            const next = {
              userId: initial.userId,
              status: statuses.find((s) => s === data.get("status")),
              mode: modes.find((s) => s === data.get("mode")),
              from,
              to,
              transaction,
            };
            if (
              Object.entries(next).every(
                ([key, value]) => filter[key as keyof Filter] === value,
              ) &&
              !filter.cursor
            )
              void query.refetch();
            setFilter(next);
          }}
        >
          <label>
            {t.status}
            <Select name="status" defaultValue={initial.status ?? ""}>
              <option value="">{t.any}</option>
              {statuses.map((s) => (
                <option key={s} value={s}>
                  {copy[s]}
                </option>
              ))}
            </Select>
          </label>
          <label>
            {copy.mode}
            <Select name="mode">
              <option value="">{t.any}</option>
              {modes.map((s) => (
                <option key={s} value={s}>
                  {copy[s]}
                </option>
              ))}
            </Select>
          </label>
          <Field name="from" type="date" label={copy.from} />
          <Field name="to" type="date" label={copy.to} />
          <div className="transaction-filter">
            <Field
              name="transaction"
              autoComplete="off"
              label={copy.tx}
              aria-describedby="tx-help"
            />
          </div>
          <Button type="submit" disabled={query.isFetching || query.isError}>
            {t.filter}
          </Button>
          <p id="tx-help">{copy.hint}</p>
        </form>
        {problem && <p role="alert">{copy[problem]}</p>}
      </section>
      {query.isPending ? (
        <LoadingState label={t.loading} layout="page" />
      ) : query.isError ? (
        <ReadError error={query.error} retry={query.refetch} />
      ) : (
        <>
          {!query.data.items.length ? (
            <EmptyState icon="card" title={copy.empty} />
          ) : (
            <ul className="members payments">
              {query.data.items.map((p) => (
                <li key={p.id}>
                  <div>
                    <Link
                      to="/payments/$paymentId"
                      params={{ paymentId: p.id }}
                      state={{
                        paymentUser: initial.userId,
                        amountsHidden: money.hidden,
                      }}
                      search={{ status: filter.status }}
                    >
                      {copy.view} · {copy[p.term]}
                    </Link>
                    <div>
                      <DateValue at={p.recorded} />
                    </div>
                    {p.transaction && (
                      <span className="payment-ref">{p.transaction}</span>
                    )}
                  </div>
                  {p.amount && <strong>{money.renderMoney(p.amount)}</strong>}
                  <span>{p.live ? copy.LIVE : copy.TEST}</span>
                  <State value={p.status}>{copy[p.status]}</State>
                </li>
              ))}
            </ul>
          )}
          <div className="choices">
            {filter.cursor && (
              <Button
                variant="secondary"
                onClick={() => setFilter({ ...filter, cursor: undefined })}
              >
                {t.first}
              </Button>
            )}
            {query.data.next && (
              <Button
                onClick={() =>
                  setFilter({ ...filter, cursor: query.data.next })
                }
              >
                {t.older}
              </Button>
            )}
          </div>
        </>
      )}
    </>
  );
}

function PaymentDetail({
  id,
  initial,
  money,
}: {
  id: string;
  initial: Filter;
  money: Money;
}) {
  const { t } = useI18n();
  const copy = useCopy();
  const profile = useQueryClient().getQueryData(me.queryKey);
  const { view, open, search } = useRecord(copy.detail);
  const query = useQuery(payment(id));
  const p = query.data;
  if (view) return view;
  return (
    <>
      <Link
        className="back"
        to="/payments"
        search={{ status: initial.status }}
        state={{ paymentUser: initial.userId, amountsHidden: money.hidden }}
      >
        {copy.back}
      </Link>
      <div className="heading">
        <h1>{copy.detail}</h1>
        {p?.amount && <AmountToggle money={money} />}
      </div>
      {query.isPending ? (
        <LoadingState label={t.loading} layout="page" />
      ) : query.isError ? (
        <ReadError error={query.error} retry={query.refetch} />
      ) : (
        p && (
          <>
            <section>
              <div className="heading">
                <h2>
                  {copy[p.term]} · {p.live ? copy.LIVE : copy.TEST}
                </h2>
                <State value={p.status}>{copy[p.status]}</State>
              </div>
              <dl className="facts">
                {p.amount && (
                  <div>
                    <dt>{copy.amount}</dt>
                    <dd>{money.renderMoney(p.amount)}</dd>
                  </div>
                )}
                <div>
                  <dt>{copy.paid}</dt>
                  <dd>
                    <DateValue at={p.recorded} />
                  </dd>
                </div>
                {p.transaction && (
                  <div>
                    <dt>{copy.tx}</dt>
                    <dd>{p.transaction}</dd>
                  </div>
                )}
              </dl>
              {p.userId ? (
                <Button
                  id="buyer"
                  icon="profile"
                  variant="secondary"
                  disabled={search.wait.blocked}
                  busy={search.isPending}
                  onClick={() => open("buyer", p.userId!)}
                >
                  {t.openUser}
                </Button>
              ) : (
                <p>{copy.deleted}</p>
              )}
              <RequestError error={search.error} />
              <RetryWait seconds={search.wait.seconds} />
            </section>
            {p.review && !p.refunded && (
              <section className="payment-review">
                <h2>{copy.review}</h2>
                <p>{copy.reasons[p.review]}</p>
                <p>{copy.resolve}</p>
              </section>
            )}
            <section>
              <h2>{copy.coverage}</h2>
              {p.start && p.end ? (
                <>
                  <dl className="facts">
                    <div>
                      <dt>{copy.start}</dt>
                      <dd>
                        <DateValue at={p.start} />
                      </dd>
                    </div>
                    <div>
                      <dt>{copy.end}</dt>
                      <dd>
                        <DateValue at={p.end} />
                      </dd>
                    </div>
                  </dl>
                  {p.refunded && <p>{copy.removed}</p>}
                </>
              ) : (
                <p>{copy.none}</p>
              )}
            </section>
            {p.refunded ? (
              <section>
                <h2>{copy.recorded}</h2>
                <dl className="facts">
                  <div>
                    <dt>{t.at}</dt>
                    <dd>
                      <DateValue at={p.refunded} />
                    </dd>
                  </div>
                  {p.reason && (
                    <div>
                      <dt>{copy.reason}</dt>
                      <dd>{copy[p.reason]}</dd>
                    </div>
                  )}
                  {p.note && (
                    <div>
                      <dt>{t.note}</dt>
                      <dd>{p.note}</dd>
                    </div>
                  )}
                </dl>
              </section>
            ) : (
              profile?.permissions.includes("payments.refund") &&
              (profile.userId === p.userId && profile.role !== "Owner" ? (
                <p>{copy.own}</p>
              ) : (
                p.preview && (
                  <RefundForm
                    key={p.preview.version + String(p.preview.late)}
                    item={p}
                    preview={p.preview}
                    refresh={() => void query.refetch()}
                  />
                )
              ))
            )}
          </>
        )
      )}
    </>
  );
}

function Effect({ preview: v, review }: { preview: Preview; review: boolean }) {
  const copy = useCopy();
  return (
    <div className="payment-effect">
      <h3>{copy.effect}</h3>
      {!v.account ? (
        <p>{copy.noAccount}</p>
      ) : review ? (
        <p>{copy.noChange}</p>
      ) : (
        <>
          <p>{copy.removedNow}</p>
          {v.account !== "ACTIVE" && <p>{copy.inactive}</p>}
          {v.graceUntil && v.paidUntil ? (
            <dl className="facts">
              {v.nextStart && (
                <>
                  <div>
                    <dt>{copy.shifted}</dt>
                    <dd>{v.moved}</dd>
                  </div>
                  <div>
                    <dt>{copy.next}</dt>
                    <dd>
                      <DateValue at={v.nextStart} />
                    </dd>
                  </div>
                </>
              )}
              <div>
                <dt>{copy.until}</dt>
                <dd>
                  <DateValue at={v.paidUntil} />
                </dd>
              </div>
              <div>
                <dt>{copy.grace}</dt>
                <dd>
                  <DateValue at={v.graceUntil} />
                </dd>
              </div>
            </dl>
          ) : (
            <p>{copy.lost}</p>
          )}
          {!!v.moved && <p>{copy.notice}</p>}
          {v.gift && (
            <p>
              {copy.gift} {v.giftUntil && <DateValue at={v.giftUntil} />}
            </p>
          )}
        </>
      )}
    </div>
  );
}

function RefundForm({
  item,
  preview,
  refresh,
}: {
  item: Item;
  preview: Preview;
  refresh: () => void;
}) {
  const { t } = useI18n();
  const copy = useCopy();
  const client = useQueryClient();
  const [expanded, setExpanded] = useState(false);
  const [reason, setReason] =
    useState<ApiSchemas["ConsoleRefundReason"]>("REQUEST");
  const [done, setDone] = useState(false);
  const [exception, setException] = useState(false);
  const late = preview.late && reason === "REQUEST";
  const command = useCommand(refund, async () => {
    await Promise.all([
      client.invalidateQueries({ queryKey: payment(item.id).queryKey }),
      client.invalidateQueries({ queryKey: operations.queryKey }),
    ]);
  });
  const blocked = command.isPending || command.wait.blocked;
  return (
    <section>
      <h2>{copy.refund}</h2>
      <p>{copy.manual}</p>
      {!expanded ? (
        <Button variant="secondary" onClick={() => setExpanded(true)}>
          {copy.refund}
        </Button>
      ) : (
        <form
          onSubmit={(e) => {
            e.preventDefault();
            if (!done || (late && !exception) || blocked) return;
            const note =
              String(new FormData(e.currentTarget).get("note")).trim() ||
              undefined;
            command.mutate({
              paymentId: item.id,
              body: {
                reason,
                note,
                version: preview.version,
                confirmation: late ? "WOMPI_REFUNDED_LATE" : "WOMPI_REFUNDED",
              },
            });
          }}
        >
          <Effect preview={preview} review={!!item.review} />
          <label>
            {copy.reason}
            <Select
              disabled={blocked}
              value={reason}
              onChange={(e) => {
                setReason(
                  reasons.find((r) => r === e.target.value) ?? "REQUEST",
                );
                setException(false);
              }}
            >
              {reasons.map((r) => (
                <option key={r} value={r}>
                  {copy[r]}
                </option>
              ))}
            </Select>
          </label>
          {late && (
            <label className="refund-check">
              <input
                type="checkbox"
                required
                disabled={blocked}
                checked={exception}
                onChange={(e) => setException(e.target.checked)}
              />
              <span>
                {copy.late} {copy.exception}
              </span>
            </label>
          )}
          <Field
            name="note"
            label={copy.note}
            hint={t.privacy}
            maxLength={1000}
            disabled={blocked}
            autoComplete="off"
          />
          <strong>{copy.irreversible}</strong>
          <label className="refund-check">
            <input
              type="checkbox"
              required
              disabled={blocked}
              checked={done}
              onChange={(e) => setDone(e.target.checked)}
            />
            {copy.done}
          </label>
          <RequestError error={command.error} />
          <RetryWait seconds={command.wait.seconds} />
          <div className="choices">
            <Button
              type="submit"
              busy={command.isPending}
              disabled={blocked || !done || (late && !exception)}
            >
              {copy.confirm}
            </Button>
            <Button
              variant="quiet"
              disabled={blocked}
              onClick={() => {
                setExpanded(false);
                setDone(false);
                setException(false);
                command.reset();
              }}
            >
              {t.cancel}
            </Button>
            {command.error && (
              <Button variant="secondary" disabled={blocked} onClick={refresh}>
                {copy.refresh}
              </Button>
            )}
          </div>
        </form>
      )}
    </section>
  );
}
