import { Field } from "@amuniva/ui";
import { useState, type ComponentProps, type ChangeEventHandler } from "react";
import { useI18n } from "../lib/i18n";
import { useMoneyFormat } from "../lib/privacy";

type AmountControl = {
  value: string;
  privatePlaceholder?: string;
  onChange: ChangeEventHandler<HTMLInputElement>;
};

// Keep suggestions in form state, out of the DOM. Only explicit edits replace them.
export function usePrivateAmount({
  value,
  onChange,
  privatePlaceholder,
}: AmountControl) {
  const { hidden } = useMoneyFormat();
  const { t } = useI18n();
  const [edited, setEdited] = useState(false);
  if (!hidden && edited) setEdited(false);
  const conceal = hidden && !edited;
  return {
    type: "text",
    placeholder:
      conceal && value ? (privatePlaceholder ?? t.amountHidden) : undefined,
    value: conceal ? "" : value,
    onChange: (event) => {
      setEdited(hidden);
      onChange(event);
    },
  } satisfies ComponentProps<"input">;
}

export function PrivateAmountField({
  privatePlaceholder,
  ...props
}: ComponentProps<typeof Field> & AmountControl) {
  const input = usePrivateAmount({ ...props, privatePlaceholder });
  return <Field {...props} {...input} />;
}

export function PrivateAmountInput({
  privatePlaceholder,
  ...props
}: ComponentProps<"input"> & AmountControl) {
  const input = usePrivateAmount({ ...props, privatePlaceholder });
  return <input {...props} {...input} />;
}
