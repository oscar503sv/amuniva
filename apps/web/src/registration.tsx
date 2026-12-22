import { LoadingState } from "@amuniva/ui";
import { useQuery } from "@tanstack/react-query";
import { useRouter, useSearch } from "@tanstack/react-router";
import { useEffect, useState } from "react";
import { takeLinkToken } from "./lib/link-token";
import { AuthPage } from "./auth";
import { PageHeader } from "./layout/page-header";
import { useI18n } from "./lib/i18n";
import { registrationPolicy } from "./lib/queries/registration";
import { storedInvitationToken } from "./lib/queries/household-invitations";
import { RequestError } from "./lib/request-error";
import { registerAccount } from "./lib/commands/registration";
import { useWriteMutation } from "./lib/use-write-mutation";

const copy = {
  es: {
    title: "Amuniva está en beta privada",
    intro:
      "Abre el enlace que recibiste por correo para crear tu cuenta. Si necesitas una invitación, escríbenos a",
    invited: "Usa la misma dirección de correo a la que llegó tu invitación.",
  },
  en: {
    title: "Amuniva is in private beta",
    intro:
      "Open the link in your email to create your account. If you need an invitation, contact us at",
    invited: "Use the email address that received your invitation.",
  },
};

export function Registration() {
  const { locale, t } = useI18n();
  const text = copy[locale];
  const { getToken, clearToken } = useRouter().options.context;
  const { redirect } = useSearch({ from: "/public/register" });
  const [link, setLink] = useState(() => ({
    token: getToken() || (redirect ? storedInvitationToken() : undefined),
    generation: 0,
  }));
  // Pasting a link into an already open registration tab only changes its fragment.
  useEffect(() => {
    function receive() {
      if (window.location.pathname !== "/register") return;
      const token = takeLinkToken(window.location, window.history);
      if (token) {
        clearToken();
        setLink((previous) => ({ token, generation: previous.generation + 1 }));
      }
    }
    window.addEventListener("hashchange", receive);
    return () => window.removeEventListener("hashchange", receive);
  }, [clearToken]);
  const invited = link.token !== undefined;
  const policy = useQuery({ ...registrationPolicy, enabled: !invited });
  const registration = useWriteMutation({
    mutationFn: registerAccount,
    retry: false,
    gcTime: 0,
  });
  if (!invited) {
    if (policy.isPending)
      return <LoadingState layout="form" label={t.loading} />;
    if (policy.isError)
      return <RequestError error={policy.error} onRetry={policy.refetch} />;
    if (policy.data.invitationRequired) {
      const support = policy.data.supportEmail;
      return (
        <>
          <PageHeader back="login">{text.title}</PageHeader>
          <p className="page-description">
            {text.intro} <a href={`mailto:${support}`}>{support}</a>.
          </p>
        </>
      );
    }
  }
  return (
    <AuthPage
      mode="register"
      key={link.generation}
      getToken={() => link.token}
      clearToken={() => {
        clearToken();
        // Keep the confirmation mounted, without retaining the proof.
        if (invited)
          setLink((current) =>
            current.generation === link.generation
              ? { ...current, token: "" }
              : current,
          );
      }}
      invitationHint={invited ? text.invited : undefined}
      registerAccount={async (payload) => {
        try {
          return await registration.mutateAsync(payload);
        } finally {
          registration.reset();
        }
      }}
    />
  );
}
