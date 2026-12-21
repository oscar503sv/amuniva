import "../../layout/planning-dialog.css";
import type { Ref, FormEvent, ReactNode } from "react";
import {
  type DialogHandle,
  Alert,
  Button,
  Field,
  Icon,
  Select,
} from "@amuniva/ui";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { PrivateMovementNotice } from "../../layout/private-movement-notice";
import { useI18n } from "../../lib/i18n";
import type { Message } from "../../lib/messages";
import { useMoneyFormat, usePrivacy } from "../../lib/privacy";
import type { Goal } from "../../lib/queries/goals";
import { useAccounts } from "../../lib/queries/accounts";
import { FinanceDialogCancel, FinanceDialog, QueryState } from "../finance";
import { moneyStringToMinor, parseAmountToMinor } from "../../lib/money";
import { todayInTimeZone } from "../../lib/effective-date";
import { isCivilDate } from "../../lib/obligation-dates";
import type { GoalCommand } from "../../lib/commands/goals";

export type GoalDialogAction =
  | { kind: "create" }
  | { kind: "edit" | "add" | "archive"; goal: Goal }
  | { kind: "void"; goal: Goal; contributionId: string };

const title: Record<GoalDialogAction["kind"], Message> = {
  create: "goalNew",
  edit: "goalEdit",
  add: "goalAdd",
  archive: "goalArchive",
  void: "goalVoid",
};

export function GoalDialog({
  action,
  spaceId,
  timeZone,
  pending,
  blocked,
  error,
  retryNotice,
  onSubmit,
  ref,
  onClose,
}: {
  action: GoalDialogAction;
  spaceId: string;
  timeZone: string;
  pending: boolean;
  blocked: boolean;
  error?: Message;
  retryNotice: ReactNode;
  onSubmit: (command: GoalCommand) => void;
  ref?: Ref<DialogHandle>;
  onClose: () => void;
}) {
  const { t, locale } = useI18n();
  const { moneyText } = useMoneyFormat();
  const { hidden } = usePrivacy();
  const goal = "goal" in action ? action.goal : undefined;
  const [localError, setLocalError] = useState<Message>();
  const [kind, setKind] = useState<"CONTRIBUTION" | "WITHDRAWAL">(
    "CONTRIBUTION",
  );
  const withdrawal = kind === "WITHDRAWAL";
  const contribution = action.kind === "add";
  const confirmation = action.kind === "void" || action.kind === "archive";
  const currency = goal?.currency ?? "USD";
  const query = useAccounts(spaceId, "ACTIVE", contribution);
  const accounts = withdrawal
    ? (goal?.earmarks ?? []).map(({ accountId, accountName, amount }) => ({
        id: accountId,
        name: accountName,
        amount,
      }))
    : (query.data ?? []).flatMap(
        ({ currency: accountCurrency, available, id, name }) =>
          accountCurrency === currency && available != null
            ? [{ id, name, amount: available }]
            : [],
      );
  const today = todayInTimeZone(timeZone);

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (pending || blocked) return;
    setLocalError(undefined);
    if (action.kind === "void") {
      onSubmit({
        kind: "void",
        goalId: action.goal.id,
        contributionId: action.contributionId,
      });
      return;
    }
    if (action.kind === "archive") {
      onSubmit({
        kind: "update",
        goalId: action.goal.id,
        body: { status: "ARCHIVED" },
      });
      return;
    }
    const form = new FormData(event.currentTarget);
    const text = (field: string) => String(form.get(field) ?? "").trim();
    const date = text("date");
    const note = String(form.get("note") ?? "");
    const name = text("name");
    const rawAmount = text("amount");
    const preserveTarget = action.kind === "edit" && hidden && rawAmount === "";
    const parsed = parseAmountToMinor(rawAmount);
    if (!parsed.ok && !preserveTarget) {
      setLocalError("goalInvalidAmount");
      return;
    }
    if (
      (date && !isCivilDate(date)) ||
      (contribution && !date) ||
      (!contribution && (!name || [...name].length > 60)) ||
      [...note].length > 280
    ) {
      setLocalError("invalidInput");
      return;
    }
    const savedTargetDate = action.kind === "edit" ? goal?.targetDate : null;
    if (
      !contribution &&
      date &&
      date !== (savedTargetDate ?? "") &&
      date < todayInTimeZone(timeZone)
    ) {
      setLocalError("goalTargetDatePast");
      return;
    }
    if (contribution && date > today) {
      setLocalError("goalContributionDateFuture");
      return;
    }
    if (action.kind === "add" && parsed.ok) {
      const accountId = text("accountId");
      if (!accounts.some((account) => account.id === accountId)) {
        setLocalError("selectAccount");
        return;
      }
      const body = {
        accountId,
        kind,
        amount: parsed.canonical,
        contributionDate: date,
        note: note || undefined,
      };
      onSubmit({
        kind: "contribute",
        goalId: action.goal.id,
        body,
      });
      return;
    }
    if (action.kind === "edit") {
      onSubmit({
        kind: "update",
        goalId: action.goal.id,
        body: {
          name,
          target: parsed.ok ? parsed.canonical : undefined,
          targetDate: date || null,
          note: note || null,
        },
      });
      return;
    }
    if (action.kind === "create" && parsed.ok) {
      const body = {
        name,
        target: parsed.canonical,
        targetDate: date || undefined,
        note: note || undefined,
      };
      onSubmit({ kind: "create", body });
    }
  }

  return (
    <FinanceDialog
      ref={ref}
      title={t[title[action.kind]]}
      onClose={onClose}
      closeDisabled={pending}
    >
      {contribution && <PrivateMovementNotice badgeOnly />}
      {goal && (
        <div className="goal-dialog-name">
          <Icon name="star" />
          {goal.name}
        </div>
      )}
      <form
        className="finance-form planning-form"
        noValidate
        onSubmit={submit}
        onChange={() => setLocalError(undefined)}
      >
        {confirmation ? (
          <p>
            {action.kind === "void" ? t.goalVoidConfirm : t.goalArchiveConfirm}
          </p>
        ) : (
          <>
            {contribution ? (
              <>
                <label className="ui-field">
                  {t.goalKind}
                  <Select
                    name="kind"
                    value={kind}
                    onChange={(event) =>
                      setKind(
                        event.target.value === "WITHDRAWAL"
                          ? "WITHDRAWAL"
                          : "CONTRIBUTION",
                      )
                    }
                    disabled={pending}
                  >
                    <option value="CONTRIBUTION">{t.goalContribution}</option>
                    <option value="WITHDRAWAL">{t.goalWithdrawal}</option>
                  </Select>
                </label>
                {!withdrawal && <QueryState query={query} />}
                {(withdrawal || query.isSuccess) && accounts.length === 0 ? (
                  withdrawal ? (
                    <p>{t.goalNoEarmarks}</p>
                  ) : (
                    <p>
                      {t.goalNoAccounts}{" "}
                      <Link to="/app/accounts" search={{ create: true }}>
                        {t.createAccount}
                      </Link>
                    </p>
                  )
                ) : (
                  <label className="ui-field">
                    {t.account}
                    <Select
                      key={kind}
                      name="accountId"
                      defaultValue={
                        withdrawal && accounts.length === 1
                          ? accounts[0]?.id
                          : ""
                      }
                      required
                      disabled={pending || !accounts.length}
                    >
                      <option value="">{t.accountPlaceholder}</option>
                      {accounts.map((account) => (
                        <option key={account.id} value={account.id}>
                          {account.name} ·{" "}
                          {withdrawal ? t.goalEarmarked : t.goalAvailable}{" "}
                          {moneyText(
                            moneyStringToMinor(account.amount, currency),
                            locale,
                            currency,
                          )}
                        </option>
                      ))}
                    </Select>
                  </label>
                )}
              </>
            ) : (
              <Field
                name="name"
                label={t.goalName}
                defaultValue={goal?.name}
                maxLength={120}
                required
                disabled={pending}
              />
            )}
            <Field
              name="amount"
              label={`${contribution ? t.amount : t.goalTarget} (${currency})`}
              type={hidden ? "password" : "text"}
              inputMode="decimal"
              autoComplete="off"
              maxLength={32}
              placeholder={
                hidden && action.kind === "edit" ? t.amountHidden : undefined
              }
              defaultValue={
                !hidden && action.kind === "edit"
                  ? action.goal.target
                  : undefined
              }
              required={action.kind !== "edit" || !hidden}
              disabled={pending}
            />
            <Field
              name="date"
              label={contribution ? t.goalContributionDate : t.goalTargetDate}
              type="date"
              min={contribution ? "1900-01-01" : today}
              max={contribution ? today : "9999-12-31"}
              defaultValue={
                contribution ? today : (goal?.targetDate ?? undefined)
              }
              required={contribution}
              disabled={pending}
            />
            <Field
              name="note"
              label={t.goalNote}
              defaultValue={
                contribution ? undefined : (goal?.note ?? undefined)
              }
              maxLength={560}
              disabled={pending}
            />
          </>
        )}
        <Alert>{localError ? t[localError] : error && t[error]}</Alert>
        {retryNotice}
        <div className="goal-actions">
          <FinanceDialogCancel />
          <Button
            type="submit"
            variant={confirmation ? "danger" : "primary"}
            busy={pending}
            disabled={blocked || (contribution && accounts.length === 0)}
          >
            {confirmation ? t[title[action.kind]] : t.save}
          </Button>
        </div>
      </form>
    </FinanceDialog>
  );
}
