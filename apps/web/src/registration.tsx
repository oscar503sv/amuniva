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
import { registrationCopy } from "./lib/catalogs/registration";

export function Registration() {
  const { locale, t } = useI18n();
  const text = registrationCopy[locale];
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
  const policy = useQuery(registrationPolicy);
  const registration = useWriteMutation({
    mutationFn: registerAccount,
    retry: false,
    gcTime: 0,
  });
  if (policy.isPending) return <LoadingState layout="form" label={t.loading} />;
  if (policy.isError)
    return <RequestError error={policy.error} onRetry={policy.refetch} />;
  const support = policy.data.supportEmail;
  const contact = <a href={`mailto:${support}`}>{support}</a>;
  if (!invited && policy.data.invitationRequired) {
    return (
      <>
        <PageHeader back="login">{text.title}</PageHeader>
        <p className="page-description">
          {text.intro} {contact}.
        </p>
      </>
    );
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
      invitationHint={
        invited ? (
          <>
            {text.invited} {contact}.
          </>
        ) : undefined
      }
      registerAccount={async (payload) => {
        try {
          return await registration.mutateAsync({ ...payload, locale });
        } finally {
          registration.reset();
        }
      }}
    />
  );
}
