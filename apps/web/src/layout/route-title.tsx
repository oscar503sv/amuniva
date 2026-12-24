import { useLayoutEffect } from "react";
import { useRouterState } from "@tanstack/react-router";
import { useI18n } from "../lib/i18n";
import type { Message } from "../lib/messages";
export function RouteTitle({ appTitle }: { appTitle?: Message }) {
  const { locale, t } = useI18n();
  const pathname = useRouterState({
    select: (state) => state.location.pathname,
  });
  useLayoutEffect(() => {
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
    ]);
    const title = appTitle ?? titles.get(pathname) ?? "notFound";
    document.title = `${t[title]} · ${t.brand}`;
  }, [locale, pathname, t, appTitle]);
  return null;
}
