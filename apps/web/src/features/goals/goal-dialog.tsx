import { Alert, Button, Field, Select } from "@amuniva/ui";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import type { FormEvent, ReactNode } from "react";
import { PrivateMovementNotice } from "../../layout/private-movement-notice";
import { useI18n } from "../../lib/i18n";
import type { Message } from "../../lib/messages";
import { useMoneyFormat, usePrivacy } from "../../lib/privacy";
import type { Goal } from "../../lib/queries/goals";
import { useAccounts } from "../../lib/queries/accounts";
import { supportsEarmarks } from "../accounts/earmarks";
import { FinanceDialog, QueryState } from "../finance";
import {
  moneyStringToMinor,
  parseAmountToMinor,
} from "../movement-form/amount";
import { todayInTimeZone } from "../movement-form/date";
import { isCivilDate } from "../obligations/dates";
import type { GoalCommand } from "./commands";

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
  idempotencyKey,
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
  idempotencyKey: (kind: "create" | "contribute", body: object) => string;
  onClose: () => void;
}) {
  const { t, locale } = useI18n();
  const { moneyText } = useMoneyFormat();
  const { hidden } = usePrivacy();
  const goal = "goal" in action ? action.goal : undefined;
  const [localError, setLocalError] = useState<Message>();
  const contribution = action.kind === "add";
  const confirmation = action.kind === "void" || action.kind === "archive";
  const currency = goal?.currency ?? "USD";
  const query = useAccounts(spaceId, "ACTIVE", contribution);
  const accounts = (query.data ?? []).filter(
    (account) => account.currency === currency && supportsEarmarks(account),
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
        kind:
          form.get("kind") === "WITHDRAWAL"
            ? ("WITHDRAWAL" as const)
            : ("CONTRIBUTION" as const),
        amount: parsed.canonical,
        contributionDate: date,
        note: note || undefined,
      };
      onSubmit({
        kind: "contribute",
        goalId: action.goal.id,
        body,
        key: idempotencyKey("contribute", body),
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
      onSubmit({ kind: "create", body, key: idempotencyKey("create", body) });
    }
  }

  return (
    <FinanceDialog
      title={t[title[action.kind]]}
      onClose={onClose}
      closeDisabled={pending}
    >
      {contribution && <PrivateMovementNotice badgeOnly />}
      <form
        className="finance-form"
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
                <QueryState query={query} />
                {query.isSuccess && accounts.length === 0 ? (
                  <p>
                    {t.goalNoAccounts}{" "}
                    <Link to="/app/accounts" search={{ create: true }}>
                      {t.createAccount}
                    </Link>
                  </p>
                ) : (
                  <label className="ui-field">
                    {t.account}
                    <Select
                      name="accountId"
                      required
                      disabled={pending || !accounts.length}
                    >
                      <option value="">{t.accountPlaceholder}</option>
                      {accounts.map((account) => (
                        <option key={account.id} value={account.id}>
                          {account.name} · {t.goalAvailable}{" "}
                          {moneyText(
                            moneyStringToMinor(
                              account.available,
                              account.currency,
                            ),
                            locale,
                            account.currency,
                          )}
                        </option>
                      ))}
                    </Select>
                  </label>
                )}
                <label className="ui-field">
                  {t.goalKind}
                  <Select name="kind" disabled={pending}>
                    <option value="CONTRIBUTION">{t.goalContribution}</option>
                    <option value="WITHDRAWAL">{t.goalWithdrawal}</option>
                  </Select>
                </label>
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
