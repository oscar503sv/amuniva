import { useEffect } from "react";
import { useRouterState } from "@tanstack/react-router";
import { useI18n } from "../lib/i18n";
import type { Message } from "../lib/messages";
export function RouteTitle() {
  const { locale, t } = useI18n();
  const pathname = useRouterState({
    select: (state) => state.location.pathname,
  });
  useEffect(() => {
    document.documentElement.lang = locale;
    const titles = new Map<string, Message>([
      ["/login", "login"],
      ["/terms", "terms"],
      ["/privacy", "privacyPolicy"],
      ["/legal-acceptance", "legalTitle"],
      ["/account-deletion", "deletionScheduled"],
      ["/register", "register"],
      ["/forgot-password", "forgotTitle"],
      ["/verify-email", "verify"],
      ["/confirm-email-change", "confirmEmailChange"],
      ["/reset-password", "reset"],
      ["/household-invitations", "invitationPreviewTitle"],
      ["/app", "personal"],
      ["/app/accounts", "accounts"],
      ["/app/activity", "activity"],
      ["/app/budgets", "budgets"],
      ["/app/goals", "goals"],
      ["/app/household", "household"],
      ["/app/household/budgets", "householdBudget"],
      ["/app/household/expenses", "sharedExpenses"],
      ["/app/household/inbox", "sharedInbox"],
      ["/app/household/balances", "balances"],
      ["/app/inbox", "settlementInbox"],
      ["/app/payments", "payments"],
      ["/app/movements/new", "movementTitle"],
      ["/app/settings/profile", "profileSettings"],
    ]);
    const title = pathname.startsWith("/app/accounts/")
      ? "accounts"
      : pathname.startsWith("/app/goals/")
        ? "goals"
        : pathname.startsWith("/app/household/expenses/")
          ? "sharedExpenseDetail"
          : (titles.get(pathname) ?? "notFound");
    document.title = `${t[title]} · ${t.brand}`;
  }, [locale, pathname, t]);
  return null;
}
