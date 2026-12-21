import type { Ref } from "react";
import { type DialogHandle, Alert, Button, Field, Select } from "@amuniva/ui";
import { useId, useState } from "react";
import { useMoneyFormat } from "../../lib/privacy";
import { useI18n } from "../../lib/i18n";
import type { Message } from "../../lib/messages";
import type { Category } from "../../lib/queries/categories";
import { FinanceDialogCancel, FinanceDialog } from "../finance";
import { parseAmountToMinor } from "../../lib/money";
import type { BudgetCommand, budgetError } from "../../lib/commands/budgets";

export type BudgetEdit =
  | { kind: "limit"; budgetId: string; amount: string | null }
  | {
      kind: "assign";
      budgetId: string;
      categoryId?: string;
      name?: string;
      amount?: string;
    }
  | { kind: "remove"; budgetId: string; categoryId: string; name: string }
  | { kind: "delete"; budgetId: string };

export function BudgetDialog({
  edit,
  categories,
  currency,
  blocked,
  pending,
  error,
  retryNotice,
  onSubmit,
  ref,
  onClose,
}: {
  edit: BudgetEdit;
  categories: Category[];
  currency: string;
  blocked: boolean;
  pending: boolean;
  error?: ReturnType<typeof budgetError>;
  retryNotice: React.ReactNode;
  onSubmit: (command: BudgetCommand) => void;
  ref?: Ref<DialogHandle>;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const { hidden } = useMoneyFormat();
  const original = "amount" in edit ? edit.amount : null;
  const [amount, setAmount] = useState(hidden ? "" : (original ?? ""));
  const [categoryId, setCategoryId] = useState(
    edit.kind === "assign" ? (edit.categoryId ?? "") : "",
  );
  const [changed, setChanged] = useState({ amount: false, category: false });
  const [localError, setLocalError] = useState<"amount" | "category">();
  const categoryErrorId = useId();
  const { budgetId } = edit;
  const confirm = edit.kind === "remove" || edit.kind === "delete";
  const selectCategory = edit.kind === "assign" && !edit.categoryId;
  const title: Message =
    edit.kind === "limit"
      ? edit.amount
        ? "budgetEditLimit"
        : "budgetSetLimit"
      : edit.kind === "assign"
        ? selectCategory
          ? "budgetAssign"
          : "budgetEditAllocation"
        : edit.kind === "remove"
          ? "budgetRemoveAllocation"
          : "budgetDelete";
  const categoryError =
    localError === "category" ||
    (!changed.category && error?.field === "category");
  const amountError =
    localError === "amount" || (!changed.amount && error?.field === "amount");

  return (
    <FinanceDialog
      ref={ref}
      title={t[title]}
      focusKey={title}
      onClose={onClose}
      closeDisabled={pending}
    >
      <form
        className="finance-form"
        noValidate
        onSubmit={(event) => {
          event.preventDefault();
          if (pending || blocked) return;
          if (confirm) {
            if (edit.kind === "remove")
              onSubmit({
                kind: "remove",
                budgetId,
                categoryId: edit.categoryId,
              });
            else onSubmit(edit);
            return;
          }
          if (edit.kind === "assign" && !categoryId) {
            setLocalError("category");
            return;
          }
          const parsed = parseAmountToMinor(amount.trim());
          if (!parsed.ok) {
            setLocalError("amount");
            return;
          }
          setLocalError(undefined);
          setChanged({ amount: false, category: false });
          onSubmit(
            edit.kind === "limit"
              ? { kind: "limit", budgetId, amount: parsed.canonical }
              : {
                  kind: "assign",
                  budgetId,
                  categoryId,
                  amount: parsed.canonical,
                },
          );
        }}
      >
        {"name" in edit && edit.name && <strong>{edit.name}</strong>}
        {hidden && original && <p>{t.budgetReplace}</p>}
        {confirm ? (
          <p>
            {edit.kind === "delete"
              ? t.budgetDeleteHint
              : t.budgetRemoveAllocationHint}
          </p>
        ) : (
          <>
            {selectCategory && (
              <label>
                {t.category}
                <Select
                  required
                  value={categoryId}
                  disabled={pending}
                  aria-invalid={categoryError || undefined}
                  aria-describedby={categoryError ? categoryErrorId : undefined}
                  onChange={(event) => {
                    setCategoryId(event.target.value);
                    setChanged((previous) => ({ ...previous, category: true }));
                    if (localError === "category") setLocalError(undefined);
                  }}
                >
                  <option value="">{t.budgetChooseCategory}</option>
                  {categories.map((category) => (
                    <option key={category.id} value={category.id}>
                      {category.name}
                    </option>
                  ))}
                </Select>
                {categoryError && (
                  <span
                    className="ui-field__error"
                    id={categoryErrorId}
                    role="alert"
                  >
                    {t.budgetInvalidCategory}
                  </span>
                )}
              </label>
            )}
            <Field
              label={`${t.amount} (${currency})`}
              inputMode="decimal"
              maxLength={32}
              required
              value={amount}
              disabled={pending}
              error={amountError ? t.budgetInvalidAmount : undefined}
              onChange={(event) => {
                setAmount(event.target.value);
                setChanged((previous) => ({ ...previous, amount: true }));
                if (localError === "amount") setLocalError(undefined);
              }}
            />
          </>
        )}
        <Alert>
          {error &&
          (!error.field ||
            (error.field === "category" && !selectCategory) ||
            (error.field === "amount" && confirm))
            ? t[error.message]
            : undefined}
        </Alert>
        {retryNotice}
        <div className="budget-actions">
          <FinanceDialogCancel />
          <Button
            type="submit"
            variant={confirm ? "danger" : "primary"}
            busy={pending}
            disabled={blocked}
          >
            {confirm ? t[title] : t.save}
          </Button>
          {edit.kind === "limit" && edit.amount !== null && (
            <Button
              variant="secondary"
              disabled={pending || blocked}
              onClick={() =>
                onSubmit({ kind: "limit", budgetId, amount: null })
              }
            >
              {t.budgetRemoveLimit}
            </Button>
          )}
        </div>
      </form>
    </FinanceDialog>
  );
}
