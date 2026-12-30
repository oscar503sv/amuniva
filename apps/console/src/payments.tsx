import {
  Button,
  EmptyState,
  Field,
  Icon,
  LoadingState,
  Select,
} from "@amuniva/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  Link,
  useLocation,
  useParams,
  useSearch,
} from "@tanstack/react-router";
import { lazy, Suspense, useState } from "react";
import type { ApiSchemas } from "@amuniva/api-client";
import { State } from "./common";
import { useRecord } from "./linked";
import { DateValue, useCopy } from "./payment-format";
import { uuid } from "./lib/filters";
import { useI18n, useTitle } from "./lib/i18n";
import { useMoneyFormat } from "./lib/money";
import { me } from "./lib/queries";
import { payment, payments } from "./lib/queries/payments";
import { ReadError, RequestError, useReadWait } from "./lib/request-error";
import { RetryWait } from "./lib/retry-wait";

const RefundForm = lazy(async () => ({
  default: (await import("./refund")).RefundForm,
}));
type Filter = ApiSchemas["ConsolePaymentFilter"];
type Money = ReturnType<typeof useMoneyFormat>;
const statuses = ["PAID", "REVIEW", "REFUNDED"] as const;
const modes = ["TEST", "LIVE"] as const;

declare module "@tanstack/react-router" {
  interface HistoryState {
    paymentUser?: string;
  }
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
  const { status } = useSearch({ strict: false });
  const paymentUser = useLocation({ select: (l) => l.state.paymentUser });
  const full = !!useQueryClient()
    .getQueryData(me.queryKey)
    ?.permissions.includes("payments.refund");
  const initial = {
    status: statuses.find((s) => s === status),
    userId: paymentUser && uuid.test(paymentUser) ? paymentUser : undefined,
  };
  return (
    <PaymentWorkspace
      key={JSON.stringify([initial, full])}
      initial={initial}
      full={full}
    />
  );
}

// Both routes share this parent. The search and cursor live only in its memory.
function PaymentWorkspace({
  initial,
  full,
}: {
  initial: Filter;
  full: boolean;
}) {
  const { paymentId } = useParams({ strict: false });
  const money = useMoneyFormat();
  const copy = useCopy();
  const [filter, setFilter] = useState(initial);
  useTitle(paymentId ? copy.detail : copy.title);
  return paymentId ? (
    <PaymentDetail
      key={paymentId}
      id={paymentId}
      initial={initial}
      money={money}
    />
  ) : (
    <PaymentList {...{ initial, filter, setFilter, full, money }} />
  );
}

function PaymentList({
  initial,
  filter,
  setFilter,
  full,
  money,
}: {
  initial: Filter;
  filter: Filter;
  setFilter: (filter: Filter) => void;
  full: boolean;
  money: Money;
}) {
  const { t } = useI18n();
  const copy = useCopy();
  const [problem, setProblem] = useState<"invalid" | "range">();
  const query = useQuery(payments(filter));
  const wait = useReadWait(query.error);
  return (
    <>
      <div className="heading">
        <h1>{copy.title}</h1>
        {full && <AmountToggle money={money} />}
      </div>
      <section>
        {initial.userId && (
          <div className="heading">
            <div>
              <strong>{copy.customer}</strong>
              <p className="record-id">{initial.userId}</p>
            </div>
            <Link to="/payments">{copy.all}</Link>
          </div>
        )}
        <search>
          <form
            className="payment-filters"
            onSubmit={(e) => {
              e.preventDefault();
              if (wait.blocked || query.isFetching) return;
              const data = new FormData(e.currentTarget);
              const transaction =
                String(data.get("transaction") ?? "").trim() || undefined;
              const from = String(data.get("from")) || undefined;
              const to = String(data.get("to")) || undefined;
              if (
                transaction &&
                (!uuid.test(transaction) || !/[1-9a-f]/i.test(transaction))
              ) {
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
              <Select name="status" defaultValue={filter.status ?? ""}>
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
              <Select name="mode" defaultValue={filter.mode ?? ""}>
                <option value="">{t.any}</option>
                {modes.map((s) => (
                  <option key={s} value={s}>
                    {copy[s]}
                  </option>
                ))}
              </Select>
            </label>
            <Field
              name="from"
              defaultValue={filter.from}
              type="date"
              label={copy.from}
            />
            <Field
              name="to"
              defaultValue={filter.to}
              type="date"
              label={copy.to}
            />
            {full && (
              <div className="transaction-filter">
                <Field
                  name="transaction"
                  defaultValue={filter.transaction}
                  autoComplete="off"
                  autoCapitalize="none"
                  spellCheck={false}
                  label={copy.tx}
                  aria-describedby="tx-help"
                />
              </div>
            )}
            <Button type="submit" disabled={query.isFetching || wait.blocked}>
              {t.filter}
            </Button>
            {full && <p id="tx-help">{copy.hint}</p>}
          </form>
        </search>
        {problem && <p role="alert">{copy[problem]}</p>}
      </section>
      {query.isPending ? (
        <LoadingState label={t.loading} layout="page" />
      ) : query.isError ? (
        <>
          <RequestError
            error={query.error}
            retry={wait.blocked ? undefined : query.refetch}
          />
          <RetryWait seconds={wait.seconds} />
        </>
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
                      }}
                      search={{ status: initial.status }}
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
        state={{ paymentUser: initial.userId }}
      >
        <Icon name="previous" />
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
                  <Suspense
                    fallback={<LoadingState label={t.loading} layout="card" />}
                  >
                    <RefundForm
                      key={p.preview.version + String(p.preview.late)}
                      item={p}
                      preview={p.preview}
                      refresh={() => void query.refetch()}
                    />
                  </Suspense>
                )
              ))
            )}
          </>
        )
      )}
    </>
  );
}
