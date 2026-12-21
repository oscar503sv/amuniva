import { AccountMark } from "../accounts";
import { EmptyState, Select } from "@amuniva/ui";
import { Link } from "@tanstack/react-router";
import { useId } from "react";
import { PrivateMovementNotice } from "../../layout/private-movement-notice";
import { useI18n } from "../../lib/i18n";
import type { Message } from "../../lib/messages";
import { useAccounts } from "../../lib/queries/accounts";
import { useCategories } from "../../lib/queries/categories";
import { QueryState } from "../finance";

const fundingTypes = new Set(["CASH", "BANK", "OTHER_ASSET", "CREDIT_CARD"]);

// Owner-only categories of the actor's personal space. The movement lands in
// that space, so the notice appears wherever the person picks one.
export function CategoryField({
  personalSpaceId,
  value,
  onChange,
  error,
  disabled,
}: {
  personalSpaceId: string;
  value: string;
  onChange: (value: string) => void;
  error?: Message;
  disabled?: boolean;
}) {
  const { t } = useI18n();
  const id = useId();
  const categories = useCategories(personalSpaceId, "EXPENSE");
  const active = categories.data?.filter(({ active }) => active) ?? [];
  return (
    <div className="ui-field">
      <label htmlFor={id}>{t.sharedCategoryLabel}</label>
      <QueryState query={categories} />
      {categories.isSuccess && (
        <Select
          id={id}
          value={value}
          disabled={disabled || active.length === 0}
          aria-invalid={error ? true : undefined}
          aria-describedby={error ? `${id}-hint ${id}-error` : `${id}-hint`}
          onChange={(event) => onChange(event.target.value)}
        >
          <option value="">{t.sharedCategoryPlaceholder}</option>
          {active.map((category) => (
            <option key={category.id} value={category.id}>
              {category.name}
            </option>
          ))}
        </Select>
      )}
      <span id={`${id}-hint`} className="ui-field__hint">
        {categories.isSuccess && active.length === 0
          ? t.sharedCategoryNoOptions
          : t.sharedCategoryHint}
      </span>
      <div aria-live="polite">
        {error && (
          <span id={`${id}-error`} className="ui-field__error">
            {t[error]}
          </span>
        )}
      </div>
    </div>
  );
}

// Active accounts and cards of the actor's personal space that can fund a
// payment. `empty` is only true once the list loaded with no eligible entry,
// so a loading or failed query never looks like a missing account.
export function useFundingAccounts(personalSpaceId: string | undefined) {
  const accounts = useAccounts(personalSpaceId ?? "");
  const eligible =
    accounts.data?.filter(({ type }) => fundingTypes.has(type)) ?? [];
  return {
    accounts,
    eligible,
    empty:
      Boolean(personalSpaceId) && accounts.isSuccess && eligible.length === 0,
  };
}

export function FundingFields({
  personalSpaceId,
  accountId,
  categoryId,
  needsCategory,
  errors,
  disabled,
  onChange,
}: {
  personalSpaceId: string;
  accountId: string;
  categoryId: string;
  needsCategory: boolean;
  errors: { account?: Message; category?: Message };
  disabled?: boolean;
  onChange: (
    change: Partial<{
      accountId: string;
      categoryId: string;
    }>,
  ) => void;
}) {
  const { t } = useI18n();
  const id = useId();
  const { accounts, eligible, empty } = useFundingAccounts(personalSpaceId);
  const selected = eligible.find((account) => account.id === accountId);
  return (
    <fieldset className="shared-fieldset" disabled={disabled}>
      <legend>{t.sharedFundingLegend}</legend>
      <PrivateMovementNotice />
      <QueryState query={accounts} />
      {empty ? (
        <div role="status" className="shared-no-accounts">
          <EmptyState
            icon="wallet"
            title={t.sharedFundingNoAccountsTitle}
            description={t.sharedFundingNoAccounts}
            action={
              <Link
                to="/app/accounts"
                search={{ status: undefined }}
                className="ui-button ui-button--secondary"
              >
                {t.sharedFundingCreateAccount}
              </Link>
            }
          />
        </div>
      ) : (
        accounts.isSuccess && (
          <div className="ui-field">
            <label htmlFor={id}>{t.sharedFundingAccountLabel}</label>
            <div className="shared-account-picker">
              {selected && <AccountMark account={selected} />}
              <Select
                id={id}
                value={accountId}
                disabled={disabled}
                aria-invalid={errors.account ? true : undefined}
                aria-describedby={errors.account ? `${id}-error` : undefined}
                onChange={(event) =>
                  onChange({ accountId: event.target.value })
                }
              >
                <option value="">{t.sharedFundingAccountPlaceholder}</option>
                {eligible.map((account) => (
                  <option key={account.id} value={account.id}>
                    {account.name}
                  </option>
                ))}
              </Select>
            </div>
            <div aria-live="polite">
              {errors.account && (
                <span id={`${id}-error`} className="ui-field__error">
                  {t[errors.account]}
                </span>
              )}
            </div>
          </div>
        )
      )}
      {needsCategory && !empty && (
        <CategoryField
          personalSpaceId={personalSpaceId}
          value={categoryId}
          error={errors.category}
          disabled={disabled}
          onChange={(next) => onChange({ categoryId: next })}
        />
      )}
    </fieldset>
  );
}
