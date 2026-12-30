import { paymentsCopy } from "./lib/catalogs/payments";
import { useI18n } from "./lib/i18n";

export function useCopy() {
  const { locale } = useI18n();
  return paymentsCopy[locale];
}
export function DateValue({ at }: { at: string }) {
  const { locale } = useI18n();
  return (
    <time dateTime={at}>
      {new Date(at).toLocaleString(locale, {
        dateStyle: "medium",
        timeStyle: "short",
        timeZone: "UTC",
      })}{" "}
      {paymentsCopy[locale].utc}
    </time>
  );
}
