import { useState } from "react";
import { useI18n } from "./i18n";
import { paymentsCopy } from "./catalogs/payments";

// The payment API returns canonical USD strings, including unexpected charges.
// Never coerce them to Number or apply the personal ledger's amount ceiling.
export function useMoneyFormat(initial = false) {
  const { locale } = useI18n();
  const copy = paymentsCopy[locale];
  const [hidden, setHidden] = useState(initial);
  function renderMoney(amount: string) {
    return hidden ? copy.masked : "USD " + amount;
  }
  return { hidden, renderMoney, toggle: () => setHidden(!hidden) };
}
