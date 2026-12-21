import { Field } from "@amuniva/ui";
import { useState, type ComponentProps, type ChangeEventHandler } from "react";
import { useI18n } from "../lib/i18n";
import { useMoneyFormat } from "../lib/privacy";

type AmountControl = {
  value: string;
  onChange: ChangeEventHandler<HTMLInputElement>;
};

// Keep suggestions in form state, out of the DOM. Only explicit edits replace them.
export function usePrivateAmount({ value, onChange }: AmountControl) {
  const { hidden } = useMoneyFormat();
  const { t } = useI18n();
  const [edited, setEdited] = useState(false);
  const conceal = hidden && !edited;
  return {
    type: hidden ? "password" : "text",
    placeholder: conceal && value ? t.amountHidden : undefined,
    value: conceal ? "" : value,
    onChange: (event) => {
      setEdited(true);
      onChange(event);
    },
  } satisfies ComponentProps<"input">;
}

export function PrivateAmountField(
  props: ComponentProps<typeof Field> & AmountControl,
) {
  const input = usePrivateAmount(props);
  return <Field {...props} {...input} />;
}
