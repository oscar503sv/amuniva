import { Link } from "@tanstack/react-router";
import { useQuery } from "@tanstack/react-query";
import { noticeLabels } from "../lib/catalogs/plus-notice";
import { useI18n } from "../lib/i18n";
import { plusQuery } from "../lib/queries/plus";

export default function PlusNotice() {
  const { locale, t } = useI18n();
  const { data } = useQuery(plusQuery);
  return data?.notice && !data.indefinite ? (
    <p role="status">
      {noticeLabels[locale][data.notice]}{" "}
      <Link to="/app/plus">{t.plusPlan}</Link>
    </p>
  ) : null;
}
