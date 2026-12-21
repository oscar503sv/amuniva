import { PageHeader } from "../../layout/page-header";
import { useI18n } from "../../lib/i18n";
import { deletionCopy } from "./deletion-copy";

export function DeletionScheduled() {
  const { locale, t } = useI18n();
  const copy = deletionCopy[locale];
  return (
    <>
      <PageHeader back="login">{t.deletionScheduled}</PageHeader>
      <p>{copy.done}</p>
      <p>{copy.shared}</p>
      <p>{copy.cancel}</p>
    </>
  );
}
