import { Icon } from "@amuniva/ui";
import "../../layout/planning-dialog.css";
import { ApiError } from "@amuniva/api-client";
import { Alert, Button, type DialogHandle, Field, Select } from "@amuniva/ui";
import {
  type FormEvent,
  type ReactNode,
  type Ref,
  useId,
  useState,
} from "react";
import { PrivateMovementNotice } from "../../layout/private-movement-notice";
import { useI18n } from "../../lib/i18n";
import type { Message } from "../../lib/messages";
import { useMoneyFormat } from "../../lib/privacy";
import { useCategories } from "../../lib/queries/categories";
import type { Goal } from "../../lib/queries/goals";
import { FinanceDialog, FinanceDialogActions, QueryState } from "../finance";
import {
  FORBIDDEN_DESCRIPTION_RE,
  moneyStringToMinor,
  parseAmountToMinor,
} from "../../lib/money";
import {
  MIN_EFFECTIVE_DATE,
  validateEffectiveDate,
} from "../../lib/effective-date";
import { goalError, type UseGoalCommand } from "../../lib/commands/goals";

const fieldMessages = {
  accountId: "selectAccount",
  amount: "goalInvalidAmount",
  effectiveDate: "dateInvalid",
  categoryId: "goalUseChooseCategory",
  description: "descriptionInvalid",
} satisfies Record<string, Message>;

type UseField = keyof typeof fieldMessages;
type FieldErrors = Partial<Record<UseField, Message>>;

function serverFieldErrors(error: Error | null): FieldErrors {
  if (!(error instanceof ApiError)) return {};
  switch (error.code) {
    case "ACCOUNT_ARCHIVED":
      return { accountId: "goalAccountArchived" };
    case "NO_EARMARK":
      return { accountId: "goalUseNoEarmark" };
    case "INSUFFICIENT_AVAILABLE":
      return { amount: "goalInsufficientAvailable" };
    case "INSUFFICIENT_CASH":
      return { amount: "insufficientCashAccount" };
    case "VALIDATION_FAILED": {
      const fields: unknown = error.details.fields;
      if (!Array.isArray(fields)) return {};
      return Object.fromEntries(
        Object.entries(fieldMessages).filter(([field]) =>
          fields.includes(field),
        ),
      );
    }
    default:
      return {};
  }
}

export function GoalUseDialog({
  ref,
  goal,
  spaceId,
  today,
  pending,
  blocked,
  error,
  retryNotice,
  onSubmit,
  onChange,
  onClose,
}: {
  ref: Ref<DialogHandle>;
  goal: Goal;
  spaceId: string;
  today: string;
  pending: boolean;
  blocked: boolean;
  error: Error | null;
  retryNotice: ReactNode;
  onSubmit: (command: UseGoalCommand) => void;
  onChange: () => void;
  onClose: () => void;
}) {
  const { t, locale } = useI18n();
  const { hidden, moneyText } = useMoneyFormat();
  const categories = useCategories(spaceId, "EXPENSE");
  const activeCategories =
    categories.data?.filter(({ active }) => active) ?? [];
  const [accountId, setAccountId] = useState(
    goal.earmarks.length === 1 ? (goal.earmarks[0]?.accountId ?? "") : "",
  );
  const [amountInput, setAmountInput] = useState("");
  const [localErrors, setLocalErrors] = useState<FieldErrors>({});
  const accountInputId = useId();
  const categoryInputId = useId();
  const accountErrorId = `${accountInputId}-error`;
  const categoryErrorId = `${categoryInputId}-error`;
  const remoteErrors = serverFieldErrors(error);
  const errors = { ...remoteErrors, ...localErrors };
  const account = goal.earmarks.find((item) => item.accountId === accountId);
  const amount = parseAmountToMinor(amountInput);
  const reserved = account
    ? BigInt(moneyStringToMinor(account.amount, goal.currency))
    : 0n;
  const topUp = amount.ok ? amount.minor - reserved : 0n;
  const hint =
    account && topUp > 0n
      ? t.goalUseTopUp.replace(
          "{amount}",
          moneyText(topUp.toString(), locale, goal.currency),
        )
      : undefined;

  function fieldMessage(field: UseField) {
    const message = errors[field];
    return message && t[message];
  }

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (pending || blocked) return;
    const form = new FormData(event.currentTarget);
    const categoryId = String(form.get("categoryId") ?? "");
    const effectiveDate = String(form.get("effectiveDate") ?? "");
    const description = String(form.get("description") ?? "")
      .trim()
      .normalize("NFC");
    const dateError = validateEffectiveDate(effectiveDate, today);
    const next: FieldErrors = {};
    if (!account) next.accountId = "selectAccount";
    if (!amount.ok) next.amount = "goalInvalidAmount";
    if (!activeCategories.some(({ id }) => id === categoryId))
      next.categoryId = "goalUseChooseCategory";
    if (dateError)
      next.effectiveDate =
        dateError === "future" ? "dateFuture" : fieldMessages.effectiveDate;
    if ([...description].length > 500) next.description = "descriptionTooLong";
    else if (FORBIDDEN_DESCRIPTION_RE.test(description))
      next.description = "descriptionInvalid";
    setLocalErrors(next);
    if (!amount.ok || Object.keys(next).length > 0) return;
    onSubmit({
      kind: "use",
      goalId: goal.id,
      body: {
        accountId,
        categoryId,
        amount: amount.canonical,
        effectiveDate,
        description: description || undefined,
      },
    });
  }

  return (
    <FinanceDialog
      ref={ref}
      title={t.goalUseAction}
      onClose={onClose}
      closeDisabled={pending}
    >
      <PrivateMovementNotice badgeOnly />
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
        onChange={() => {
          setLocalErrors({});
          if (error) onChange();
        }}
      >
        <div className="ui-field">
          <label htmlFor={accountInputId}>{t.account}</label>
          <Select
            id={accountInputId}
            name="accountId"
            value={accountId}
            onChange={(event) => setAccountId(event.target.value)}
            required
            disabled={pending}
            aria-invalid={Boolean(errors.accountId)}
            aria-describedby={errors.accountId ? accountErrorId : undefined}
          >
            <option value="">{t.accountPlaceholder}</option>
            {goal.earmarks.map((item) => (
              <option key={item.accountId} value={item.accountId}>
                {item.accountName} · {t.goalEarmarked}{" "}
                {moneyText(
                  moneyStringToMinor(item.amount, goal.currency),
                  locale,
                  goal.currency,
                )}
              </option>
            ))}
          </Select>
          {errors.accountId && (
            <span id={accountErrorId} className="ui-field__error" role="alert">
              {fieldMessage("accountId")}
            </span>
          )}
        </div>
        <Field
          name="amount"
          label={`${t.amount} (${goal.currency})`}
          type={hidden ? "password" : "text"}
          inputMode="decimal"
          autoComplete="off"
          maxLength={32}
          value={amountInput}
          onChange={(event) => setAmountInput(event.target.value)}
          error={fieldMessage("amount")}
          hint={hint}
          required
          disabled={pending}
        />
        <Field
          name="effectiveDate"
          label={t.effectiveDate}
          type="date"
          min={MIN_EFFECTIVE_DATE}
          max={today}
          defaultValue={today}
          error={fieldMessage("effectiveDate")}
          required
          disabled={pending}
        />
        <QueryState query={categories} />
        <div className="ui-field">
          <label htmlFor={categoryInputId}>{t.category}</label>
          <Select
            id={categoryInputId}
            name="categoryId"
            defaultValue=""
            required
            disabled={pending || !activeCategories.length}
            aria-invalid={Boolean(errors.categoryId)}
            aria-describedby={errors.categoryId ? categoryErrorId : undefined}
          >
            <option value="">{t.goalUseChooseCategory}</option>
            {activeCategories.map(({ id, name }) => (
              <option key={id} value={id}>
                {name}
              </option>
            ))}
          </Select>
          {errors.categoryId && (
            <span id={categoryErrorId} className="ui-field__error" role="alert">
              {fieldMessage("categoryId")}
            </span>
          )}
        </div>
        <Field
          name="description"
          label={t.description}
          maxLength={1000}
          error={fieldMessage("description")}
          disabled={pending}
        />
        <Alert>
          {error && !Object.keys(remoteErrors).length && t[goalError(error)]}
        </Alert>
        {retryNotice}
        <FinanceDialogActions>
          <Button
            type="submit"
            busy={pending}
            disabled={blocked || !activeCategories.length}
          >
            {t.goalUseAction}
          </Button>
        </FinanceDialogActions>
      </form>
    </FinanceDialog>
  );
}
