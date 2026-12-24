import { Button, LoadingState } from "@amuniva/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Navigate, useRouter } from "@tanstack/react-router";
import { useRef, useState } from "react";
import LegalCheckbox from "../../layout/legal-checkbox";
import { PageHeader } from "../../layout/page-header";
import { postAuth } from "../../lib/api";
import { acceptLegal } from "../../lib/commands/security";
import { publishRevocation } from "../../lib/household-revocation";
import { TitledPublicLayout } from "../../layout/public-layout";
import { I18n, useI18n } from "../../lib/i18n";
import { legalVersion } from "../../lib/legal";
import { sessionIdentityQuery } from "../../lib/profile";
import { errorStatus } from "../../lib/errors";
import { RequestError } from "../../lib/request-error";
import { RetryWait, useRetryWait } from "../../lib/retry-wait";
import { clearSessionCache } from "../../lib/session-cache";
import { useWriteMutation } from "../../lib/use-write-mutation";
import { SecuritySection } from "./security-section";
import "./profile.css";

const copy = {
  es: {
    intro:
      "Actualizamos los Términos y la Política de privacidad. Lee la versión del",
    options:
      "Puedes descargar tus datos, cambiar tu contraseña, solicitar la eliminación de tu cuenta o cerrar sesión sin aceptar.",
    submit: "Aceptar y continuar",
  },
  en: {
    intro: "We updated the Terms and Privacy Policy. Review the version dated",
    options:
      "You can download your data, change your password, request account deletion or sign out without accepting.",
    submit: "Accept and continue",
  },
};

type Destination = "/app" | "/household-invitations";

export function LegalAcceptance({ destination }: { destination: Destination }) {
  const { t, setLocale } = useI18n();
  const [confirmed, setConfirmed] = useState(false);
  const session = useQuery({
    ...sessionIdentityQuery,
    staleTime: 0,
    gcTime: 0,
    refetchOnMount: "always",
  });
  if (errorStatus(session.error) === 401)
    return <Navigate to="/login" replace />;
  // A failed first fetch also counts as fetched, but cannot confirm cached data.
  if (
    session.isPending ||
    !session.isFetchedAfterMount ||
    (session.isError && (!session.data || !confirmed))
  )
    return (
      <TitledPublicLayout>
        {session.isError && session.isFetchedAfterMount ? (
          <RequestError error={session.error} onRetry={session.refetch} />
        ) : (
          <LoadingState layout="form" label={t.loading} />
        )}
      </TitledPublicLayout>
    );
  if (!confirmed) setConfirmed(true);
  if (!session.data.legalAcceptanceRequired)
    return <Navigate to={destination} replace />;
  return (
    <I18n initial={session.data.preferredLocale} onChange={setLocale}>
      <TitledPublicLayout>
        <AcceptanceForm
          destination={destination}
          version={session.data.legalVersion}
        />
      </TitledPublicLayout>
    </I18n>
  );
}

function AcceptanceForm({
  destination,
  version,
}: {
  destination: Destination;
  version: string;
}) {
  const { t, locale } = useI18n();
  const labels = copy[locale];
  const router = useRouter();
  const client = useQueryClient();
  const form = useRef<HTMLFormElement>(null);
  const retry = useRetryWait();
  const action = useWriteMutation({
    gcTime: 0,
    mutationFn: async (choice: "accept" | "logout") => {
      if (choice === "accept") await acceptLegal(legalVersion);
      else await postAuth("logout");
    },
    onError: retry.block,
    onSuccess: async (_, choice) => {
      if (choice === "logout") publishRevocation(null, client);
      await clearSessionCache(client);
      router.clearCache();
      await router.navigate({
        to: choice === "logout" ? "/login" : destination,
        replace: true,
      });
    },
  });
  if (errorStatus(action.error) === 401)
    return <Navigate to="/login" replace />;
  const outdated = version !== legalVersion;
  return (
    <>
      <PageHeader>{t.legalTitle}</PageHeader>
      <p>
        {labels.intro} <time>{version}</time>.
      </p>
      <form
        className="auth-form"
        ref={form}
        onSubmit={(event) => {
          event.preventDefault();
          if (!outdated && !retry.blocked && form.current?.checkValidity())
            action.mutate("accept");
        }}
      >
        {outdated ? (
          <Button type="button" onClick={() => window.location.reload()}>
            {t.reloadPage}
          </Button>
        ) : (
          <>
            <LegalCheckbox disabled={action.isPending} />
            <Button
              type="submit"
              busy={action.isPending}
              disabled={retry.blocked}
            >
              {labels.submit}
            </Button>
          </>
        )}
        <RetryWait wait={retry.wait} />
        {action.isError && !retry.wait && (
          <RequestError
            error={action.error}
            onRetry={() =>
              action.variables === "logout"
                ? action.mutate("logout")
                : form.current?.requestSubmit()
            }
          />
        )}
        <p>{labels.options}</p>
        <Button
          type="button"
          variant="secondary"
          onClick={() => action.mutate("logout")}
          disabled={action.isPending || retry.blocked}
        >
          {t.logout}
        </Button>
      </form>
      <SecuritySection />
    </>
  );
}
