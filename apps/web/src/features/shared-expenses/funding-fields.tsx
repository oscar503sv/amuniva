import { SegmentedControl, Select } from "@amuniva/ui";
import { useId } from "react";
import { PrivateMovementNotice } from "../../layout/private-movement-notice";
import { useI18n } from "../../lib/i18n";
import type { Message } from "../../lib/messages";
import { useAccounts } from "../../lib/queries/accounts";
import { useCategories } from "../../lib/queries/categories";
import { QueryState } from "../finance";
import type { Funding } from "./register-form";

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

export function FundingFields({
  personalSpaceId,
  funding,
  accountId,
  categoryId,
  needsCategory,
  errors,
  disabled,
  onChange,
}: {
  personalSpaceId: string;
  funding: Funding;
  accountId: string;
  categoryId: string;
  needsCategory: boolean;
  errors: { account?: Message; category?: Message };
  disabled?: boolean;
  onChange: (
    change: Partial<{
      funding: Funding;
      accountId: string;
      categoryId: string;
    }>,
  ) => void;
}) {
  const { t } = useI18n();
  const id = useId();
  const accounts = useAccounts(personalSpaceId);
  const eligible =
    accounts.data?.filter(({ type }) => fundingTypes.has(type)) ?? [];
  return (
    <fieldset className="shared-fieldset" disabled={disabled}>
      <legend>{t.sharedFundingLegend}</legend>
      <SegmentedControl<Funding>
        label={t.sharedFundingLegend}
        value={funding}
        disabled={disabled}
        options={[
          { value: "ACCOUNT", label: t.sharedFundingAccount },
          { value: "EXTERNAL", label: t.sharedFundingExternal },
        ]}
        onChange={(next) => onChange({ funding: next })}
      />
      {funding === "EXTERNAL" ? (
        <p className="shared-hint">{t.sharedFundingExternalHint}</p>
      ) : (
        <>
          <PrivateMovementNotice />
          <div className="ui-field">
            <label htmlFor={id}>{t.sharedFundingAccountLabel}</label>
            <QueryState query={accounts} />
            {accounts.isSuccess && (
              <Select
                id={id}
                value={accountId}
                disabled={disabled || eligible.length === 0}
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
            )}
            {accounts.isSuccess && eligible.length === 0 && (
              <span className="ui-field__hint">
                {t.sharedFundingNoAccounts}
              </span>
            )}
            <div aria-live="polite">
              {errors.account && (
                <span id={`${id}-error`} className="ui-field__error">
                  {t[errors.account]}
                </span>
              )}
            </div>
          </div>
          {needsCategory && (
            <CategoryField
              personalSpaceId={personalSpaceId}
              value={categoryId}
              error={errors.category}
              disabled={disabled}
              onChange={(next) => onChange({ categoryId: next })}
            />
          )}
        </>
      )}
    </fieldset>
  );
}
