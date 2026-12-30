import { useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useI18n } from "./i18n";
import { profileQuery } from "./profile";

export function PlusLink() {
  const { t } = useI18n();
  const profile = useQueryClient().getQueryData(profileQuery.queryKey);
  return profile?.billingEnabled ? (
    <Link to="/app/plus">{t.plusPlan}</Link>
  ) : null;
}
