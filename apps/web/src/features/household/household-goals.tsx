import { Alert, Button, Field, Select, type DialogHandle } from "@amuniva/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useId, useRef, useState, type FormEvent } from "react";
import { useI18n } from "../../lib/i18n";
import { householdGoalsCopy } from "../../lib/catalogs/household-goals";
import { useMoneyFormat } from "../../lib/privacy";
import { moneyStringToMinor, parseAmountToMinor } from "../../lib/money";
import {
  useHomeGoals,
  useMyHomeFunds,
  type HomeGoal,
  homeGoalsKey,
} from "../../lib/queries/household-goals";
import {
  writeHomeGoal,
  type HomeCommand,
} from "../../lib/commands/household-goals";
import { invalidateSharedExpenses } from "../../lib/commands/shared-expenses";
import { usePersonalSpace } from "../../lib/queries/spaces";
import { formatCivilDate } from "../../lib/obligation-dates";
import { useHouseholdMembers } from "../../lib/queries/household-members";
import { useAccounts } from "../../lib/queries/accounts";
import { useCategories } from "../../lib/queries/categories";
import { invalidateSpaceFinance } from "../../lib/queries/finance";
import { useWriteMutation } from "../../lib/use-write-mutation";
import { todayInTimeZone } from "../../lib/effective-date";
import { RetryWait, useRetryWait } from "../../lib/retry-wait";
import { RequestError } from "../../lib/request-error";
import { goalError } from "../../lib/commands/goals";
import { FinanceDialog, FinanceDialogActions, QueryState } from "../finance";
import "./household-goals.css";

type Action =
  | { kind: "create"; goal?: undefined }
  | {
      kind: "edit" | "add" | "withdraw" | "pay" | "archive" | "restore";
      goal: HomeGoal;
    };

export default function HouseholdGoals({
  home,
  timeZone,
}: {
  home: string;
  timeZone: string;
}) {
  const { t, locale } = useI18n();
  const copy = householdGoalsCopy[locale];
  const goals = useHomeGoals(home);
  const personal = usePersonalSpace();
  const spaceId = personal.data?.id ?? "";
  const mine = useMyHomeFunds(spaceId);
  const me = useHouseholdMembers(home).data?.find(
    (member) => member.isSelf,
  )?.id;
  const { hidden, renderMoney } = useMoneyFormat();
  const money = (amount: string) =>
    renderMoney(moneyStringToMinor(amount), locale, "USD");
  const [action, setAction] = useState<Action>();
  const [paid, setPaid] = useState(false);
  const open = (a: Action) => {
    setPaid(false);
    setAction(a);
  };
  return (
    <section className="home-goals">
      <p>{copy.intro}</p>
      <QueryState query={goals} layout="list" />
      <QueryState query={personal} layout="list" />
      {spaceId && <QueryState query={mine} layout="list" />}
      {goals.isSuccess && (
        <>
          {goals.data.length === 0 && <p>{copy.empty}</p>}
          <div>
            <Button icon="plus" onClick={() => open({ kind: "create" })}>
              {t.goalNew}
            </Button>
          </div>
          {paid && <p role="status">{copy.recorded}</p>}
          {goals.data.map((goal) => {
            const own = mine.data?.filter((e) => e.goalId === goal.id) ?? [];
            const active = goal.status === "ACTIVE";
            const free = BigInt(moneyStringToMinor(goal.spendable));
            const percent =
              (BigInt(moneyStringToMinor(goal.progress)) * 100n) /
              BigInt(moneyStringToMinor(goal.target));
            const people = new Map<string, HomeGoal["contributions"]>();
            for (const entry of goal.contributions) {
              const entries = people.get(entry.userId) ?? [];
              entries.push(entry);
              people.set(entry.userId, entries);
            }
            return (
              <article className="home-goal" key={goal.id}>
                <div className="household-row">
                  <h4>{goal.name}</h4>
                  {!active ? (
                    <span>{t.goalArchivedStatus}</span>
                  ) : (
                    goal.targetDate && (
                      <time dateTime={goal.targetDate}>
                        {formatCivilDate(goal.targetDate, locale)}
                      </time>
                    )
                  )}
                </div>
                <p>
                  {t.goalProgress} ·{" "}
                  <strong>
                    {money(goal.progress)} / {money(goal.target)}
                  </strong>
                </p>
                {!hidden && (
                  <progress
                    aria-label={t.goalProgress}
                    value={(percent > 100n ? 100n : percent).toString()}
                    max="100"
                  />
                )}
                <dl>
                  {[
                    [copy.free, renderMoney(free.toString(), locale, "USD")],
                    [copy.held, money(goal.committed)],
                    [t.goalUsed, money(goal.used)],
                  ].map(([label, value]) => (
                    <div key={String(label)}>
                      <dt>{label}</dt>
                      <dd>{value}</dd>
                    </div>
                  ))}
                </dl>
                {own.some((e) => e.reversed) && (
                  <p role="status">{copy.reversed}</p>
                )}
                {people.size > 0 && (
                  <details>
                    <summary>{copy.history}</summary>
                    {Array.from(people, ([id, entries]) => (
                      <section key={id}>
                        <div className="household-row">
                          <strong>
                            {entries[0]?.displayName ||
                              t.householdUnnamedMember}
                            {me === id && <small> · {t.sharedYou}</small>}
                          </strong>
                          <strong>
                            {renderMoney(
                              entries
                                .reduce(
                                  (sum, e) =>
                                    sum +
                                    BigInt(moneyStringToMinor(e.reserved)) +
                                    BigInt(moneyStringToMinor(e.used)),
                                  0n,
                                )
                                .toString(),
                              locale,
                              "USD",
                            )}
                          </strong>
                        </div>
                        <ul>
                          {entries.map((entry, i) => (
                            <li key={i}>
                              <time dateTime={entry.date}>
                                {formatCivilDate(entry.date, locale)}
                              </time>{" "}
                              · {money(entry.amount)}
                              {entry.reserved !== entry.amount && (
                                <>
                                  {" "}
                                  · {copy.remaining} {money(entry.reserved)} ·{" "}
                                  {t.goalUsed} {money(entry.used)}
                                </>
                              )}
                            </li>
                          ))}
                        </ul>
                      </section>
                    ))}
                  </details>
                )}
                <div className="household-actions">
                  {active && spaceId && (
                    <>
                      <Button onClick={() => open({ kind: "add", goal })}>
                        {copy.add}
                      </Button>
                      {own.some((e) => e.reserved !== e.committed) && (
                        <Button
                          variant="secondary"
                          onClick={() => open({ kind: "withdraw", goal })}
                        >
                          {copy.withdraw}
                        </Button>
                      )}
                      {free > 0n && (
                        <Button
                          variant="secondary"
                          onClick={() => open({ kind: "pay", goal })}
                        >
                          {copy.pay}
                        </Button>
                      )}
                    </>
                  )}
                  {goal.canEdit && (
                    <>
                      {active && (
                        <Button
                          variant="quiet"
                          onClick={() => open({ kind: "edit", goal })}
                        >
                          {t.goalEdit}
                        </Button>
                      )}
                      <Button
                        variant="quiet"
                        onClick={() =>
                          open({ kind: active ? "archive" : "restore", goal })
                        }
                      >
                        {active ? t.goalArchive : t.goalReactivate}
                      </Button>
                    </>
                  )}
                </div>
              </article>
            );
          })}
        </>
      )}
      {action && (
        <GoalEditor
          action={action}
          home={home}
          spaceId={spaceId}
          today={todayInTimeZone(timeZone)}
          onClose={() => setAction(undefined)}
          onPaid={() => setPaid(true)}
        />
      )}
    </section>
  );
}

function GoalEditor({
  action,
  home,
  spaceId,
  today,
  onClose,
  onPaid,
}: {
  action: Action;
  home: string;
  spaceId: string;
  today: string;
  onClose: () => void;
  onPaid: () => void;
}) {
  const { t, locale } = useI18n();
  const copy = householdGoalsCopy[locale];
  const { kind, goal } = action;
  const title = {
    create: t.goalNew,
    edit: t.goalEdit,
    archive: t.goalArchive,
    restore: t.goalReactivate,
    add: copy.add,
    withdraw: copy.withdraw,
    pay: copy.pay,
  }[kind];
  const meta = kind === "create" || kind === "edit";
  const pay = kind === "pay";
  const funding = pay || kind === "add" || kind === "withdraw";
  const accounts = useAccounts(spaceId, "ACTIVE", funding);
  const categories = useCategories(pay ? spaceId : undefined, "EXPENSE");
  const mine = useMyHomeFunds(spaceId);
  const eligible =
    accounts.data?.filter((a) =>
      pay
        ? ["BANK", "CASH", "OTHER_ASSET", "CREDIT_CARD"].includes(a.type)
        : kind === "withdraw"
          ? mine.data?.some(
              (e) =>
                e.goalId === goal.id &&
                e.accountId === a.id &&
                e.reserved !== e.committed,
            )
          : a.earmarked != null,
    ) ?? [];
  const { hidden, moneyText } = useMoneyFormat();
  const [invalid, setInvalid] = useState(false);
  const ref = useRef<DialogHandle>(null);
  const form = useRef<HTMLFormElement>(null);
  const client = useQueryClient();
  const wait = useRetryWait();
  const accountId = useId();
  const categoryId = useId();
  const mutation = useWriteMutation({
    mutationFn: (c: HomeCommand) => writeHomeGoal(client, home, c),
    retry: false,
    onSuccess: async () => {
      if (pay) await invalidateSharedExpenses(client, home, "ledger");
      else
        await Promise.all([
          client.invalidateQueries({ queryKey: homeGoalsKey(home) }),
          funding && invalidateSpaceFinance(client, spaceId),
        ]);
      if (pay) onPaid();
      ref.current?.close();
    },
    onError: (error) => {
      wait.block(error);
      void client.invalidateQueries({ queryKey: homeGoalsKey(home) });
    },
  });
  const busy = mutation.isPending;
  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy || wait.blocked) return;
    const data = new FormData(event.currentTarget);
    const value = (key: string) =>
      String(data.get(key) ?? "")
        .trim()
        .normalize("NFC");
    if (kind === "archive" || kind === "restore") {
      mutation.mutate({
        kind: "edit",
        goalId: goal.id,
        body: {
          name: goal.name,
          target: goal.target,
          targetDate: goal.targetDate ?? undefined,
          status: kind === "archive" ? "ARCHIVED" : "ACTIVE",
        },
      });
      return;
    }
    const amount = parseAmountToMinor(
      value("amount") || (hidden && meta && goal?.target) || "",
    );
    if (!amount.ok) {
      setInvalid(true);
      return;
    }
    if (kind === "create" || kind === "edit") {
      const body = {
        name: value("name"),
        target: amount.canonical,
        targetDate: value("date") || undefined,
        status: "ACTIVE" as const,
      };
      mutation.mutate(
        kind === "create"
          ? { kind: "create", body }
          : { kind: "edit", goalId: goal.id, body },
      );
      return;
    }
    const accountId = value("account");
    const date = value("date");
    mutation.mutate(
      kind === "pay"
        ? {
            kind: "pay",
            goalId: goal.id,
            body: {
              accountId,
              categoryId: value("category"),
              description: value("description"),
              totalMinor: amount.minor.toString(),
              expenseDate: date,
            },
          }
        : {
            kind: "fund",
            goalId: goal.id,
            body: {
              accountId,
              kind: kind === "withdraw" ? "WITHDRAWAL" : "CONTRIBUTION",
              amount: amount.canonical,
              contributionDate: date,
            },
          },
    );
  }
  return (
    <FinanceDialog
      title={title}
      ref={ref}
      closeDisabled={busy}
      onClose={onClose}
    >
      <form
        className="finance-form planning-form home-goal-editor"
        ref={form}
        onSubmit={submit}
        onChange={() => {
          setInvalid(false);
          if (mutation.error) mutation.reset();
        }}
      >
        {goal && <strong>{goal.name}</strong>}
        {kind === "archive" && (
          <p>
            {goal.reserved === "0.00"
              ? t.goalArchiveConfirm
              : t.goalHasEarmarks}
          </p>
        )}
        {meta && (
          <Field
            label={t.goalName}
            name="name"
            defaultValue={goal?.name}
            required
            maxLength={60}
          />
        )}
        {pay && (
          <>
            <p>{copy.payHint}</p>
            <Field
              label={t.sharedFormDescription}
              name="description"
              required
              defaultValue={goal.name}
              maxLength={500}
            />
          </>
        )}
        {funding && (
          <>
            <QueryState query={accounts} layout="list" />
            {accounts.isSuccess && eligible.length === 0 && (
              <p>{pay ? t.sharedFundingNoAccounts : t.goalNoAccounts}</p>
            )}
            <div className="ui-field">
              <label htmlFor={accountId}>
                {pay ? t.sharedFundingAccountLabel : t.account}
              </label>
              <Select id={accountId} name="account" required defaultValue="">
                <option value="">{t.accountPlaceholder}</option>
                {eligible.map((a) => {
                  const own = mine.data?.find(
                    (e) => e.goalId === goal?.id && e.accountId === a.id,
                  );
                  const free = own
                    ? BigInt(moneyStringToMinor(own.reserved)) -
                      BigInt(moneyStringToMinor(own.committed))
                    : 0n;
                  return (
                    <option key={a.id} value={a.id}>
                      {a.name}
                      {kind === "withdraw" &&
                        ` · ${moneyText(free.toString(), locale, "USD")}`}
                    </option>
                  );
                })}
              </Select>
            </div>
            {kind === "withdraw" && <p>{copy.blocked}</p>}
          </>
        )}
        {pay && (
          <>
            <QueryState query={categories} layout="list" />
            <div className="ui-field">
              <label htmlFor={categoryId}>{t.sharedCategoryLabel}</label>
              <Select id={categoryId} name="category" required defaultValue="">
                <option value="">{t.sharedCategoryPlaceholder}</option>
                {categories.data
                  ?.filter((c) => c.active)
                  .map((c) => (
                    <option value={c.id} key={c.id}>
                      {c.name}
                    </option>
                  ))}
              </Select>
            </div>
          </>
        )}
        {(meta || funding) && (
          <>
            <Field
              label={`${meta ? t.goalTarget : t.amount} (${t.usdCurrency})`}
              type={hidden ? "password" : "text"}
              name="amount"
              inputMode="decimal"
              autoComplete="off"
              maxLength={32}
              required={!(hidden && kind === "edit")}
              defaultValue={meta && !hidden ? goal?.target : undefined}
              placeholder={
                hidden && kind === "edit" ? t.amountHidden : undefined
              }
            />
            <Field
              name="date"
              type="date"
              label={
                meta
                  ? t.goalTargetDate
                  : pay
                    ? t.sharedExpenseDate
                    : t.goalContributionDate
              }
              defaultValue={meta ? (goal?.targetDate ?? undefined) : today}
              required={funding}
              min={
                meta
                  ? goal?.targetDate && goal.targetDate < today
                    ? goal.targetDate
                    : today
                  : "1900-01-01"
              }
              max={funding ? today : "9999-12-31"}
            />
          </>
        )}
        <Alert>{invalid && t.goalInvalidAmount}</Alert>
        {mutation.error && !wait.blocked && (
          <RequestError
            error={mutation.error}
            fallback={goalError(mutation.error)}
            onRetry={() => form.current?.requestSubmit()}
            busy={busy}
          />
        )}
        <RetryWait wait={wait.wait} />
        <FinanceDialogActions>
          <Button
            type="submit"
            busy={busy}
            disabled={
              wait.blocked ||
              (funding && !eligible.length) ||
              (kind === "archive" && goal.reserved !== "0.00")
            }
          >
            {title}
          </Button>
        </FinanceDialogActions>
      </form>
    </FinanceDialog>
  );
}
