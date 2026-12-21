import type { ApiSchemas } from "@amuniva/api-client";
import { Select } from "@amuniva/ui";
import type { ReactNode, Ref } from "react";
import { useI18n } from "../../lib/i18n";
import type { Message } from "../../lib/messages";
import { moneyStringToMinor } from "../../lib/money";
import { useMoneyFormat } from "../../lib/privacy";
import { AccountMark } from "../accounts";

type Account = ApiSchemas["Account"];

const ACCOUNT_TYPE_MESSAGES: Record<Account["type"], Message> = {
  CASH: "accountTypeCash",
  BANK: "accountTypeBank",
  OTHER_ASSET: "accountTypeOtherAsset",
  CREDIT_CARD: "accountTypeCreditCard",
  OTHER_LIABILITY: "accountTypeOtherLiability",
  LOAN: "accountTypeLoan",
  INFORMAL_DEBT: "accountTypeInformalDebt",
  RECEIVABLE: "accountTypeReceivable",
};

export function FieldFrame({
  id,
  label,
  hint,
  error,
  children,
}: {
  id: string;
  label: string;
  hint?: string;
  error?: string;
  children: (ids: {
    describedBy: string | undefined;
    invalid: boolean;
  }) => ReactNode;
}) {
  const hintId = hint ? `${id}-hint` : undefined;
  const errorId = error ? `${id}-error` : undefined;
  return (
    <div className="ui-field">
      <label htmlFor={id}>{label}</label>
      {children({
        describedBy: [hintId, errorId].filter(Boolean).join(" ") || undefined,
        invalid: Boolean(error),
      })}
      {hint && (
        <span id={hintId} className="ui-field__hint">
          {hint}
        </span>
      )}
      <div aria-live="polite">
        {error && (
          <span id={errorId} className="ui-field__error">
            {error}
          </span>
        )}
      </div>
    </div>
  );
}

export function AccountField({
  id,
  label,
  options,
  value,
  error,
  ref,
  onChange,
  showFunds = false,
}: {
  id: string;
  label: string;
  options: Account[];
  value: string;
  error?: string;
  ref: Ref<HTMLSelectElement>;
  onChange: (value: string) => void;
  showFunds?: boolean;
}) {
  const { t, locale } = useI18n();
  const { hidden, visualMoney } = useMoneyFormat();
  const selected = options.find(({ id }) => id === value);

  function details({ balance, currency, earmarked, available }: Account) {
    const format = (amount: string) =>
      visualMoney(moneyStringToMinor(amount, currency), locale, currency);
    return showFunds && earmarked != null && available != null
      ? `${t.balance} ${format(balance)} · ${t.goalEarmarked} ${format(earmarked)} · ${t.goalAvailable} ${format(available)}`
      : format(balance);
  }

  return (
    <FieldFrame id={id} label={label} error={error}>
      {({ describedBy, invalid }) => (
        <div className="movement-account">
          <Select
            id={id}
            ref={ref}
            value={value}
            aria-invalid={invalid || undefined}
            aria-describedby={describedBy}
            onChange={(event) => onChange(event.target.value)}
          >
            <option value="">{t.accountPlaceholder}</option>
            {options.map((account) => {
              const name = `${account.name} · ${t[ACCOUNT_TYPE_MESSAGES[account.type]]}`;
              return (
                <option
                  key={account.id}
                  value={account.id}
                  aria-label={
                    hidden ? `${name} · ${t.amountHidden}` : undefined
                  }
                >
                  {name} · {details(account)}
                </option>
              );
            })}
          </Select>
          {selected && (
            <div
              key={selected.id}
              className="movement-account__selection"
              aria-hidden="true"
            >
              <AccountMark account={selected} />
              <div>
                <strong>{selected.name}</strong>
                <small>
                  {t[ACCOUNT_TYPE_MESSAGES[selected.type]]} ·{" "}
                  {hidden ? t.amountHidden : details(selected)}
                </small>
              </div>
            </div>
          )}
        </div>
      )}
    </FieldFrame>
  );
}
