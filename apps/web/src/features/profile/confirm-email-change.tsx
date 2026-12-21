import { Alert, Button, LoadingState } from "@amuniva/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useRouter } from "@tanstack/react-router";
import { AuthPage } from "../../auth";
import { PageHeader } from "../../layout/page-header";
import { confirmEmailChange } from "../../lib/commands/security";
import { errorMessage } from "../../lib/errors";
import { useI18n } from "../../lib/i18n";
import { confirmationSessionQuery } from "../../lib/queries/security";
import { RequestError } from "../../lib/request-error";
import { RetryWait, useRetryWait } from "../../lib/retry-wait";
import { clearSessionCache } from "../../lib/session-cache";
import { useWriteMutation } from "../../lib/use-write-mutation";
import { securityCopy } from "./security-copy";

export function ConfirmEmailChange({
  getToken,
  clearToken,
}: {
  getToken: () => string | undefined;
  clearToken: () => void;
}) {
  const { t, locale } = useI18n();
  const labels = securityCopy[locale];
  const client = useQueryClient();
  const router = useRouter();
  const retry = useRetryWait();
  const token = getToken();
  const session = useQuery({ ...confirmationSessionQuery, enabled: !!token });
  const change = useWriteMutation({
    gcTime: 0,
    mutationFn: () => confirmEmailChange(getToken()!),
    onError: (error) => {
      retry.block(error);
      if (errorMessage(error) === "invalidLink") clearToken();
      if (errorMessage(error) === "sessionExpired") void session.refetch();
    },
    onSuccess: async () => {
      clearToken();
      await clearSessionCache(client);
      router.clearCache();
    },
  });
  if (token && session.isPending)
    return <LoadingState layout="form" label={t.loading} />;
  if (token && session.isError)
    return <RequestError error={session.error} onRetry={session.refetch} />;
  if (token && !session.data)
    return (
      <>
        <p className="page-description">{labels.login}</p>
        <AuthPage mode="login" onSignedIn={() => void session.refetch()} />
      </>
    );
  function submit() {
    if (!getToken() || retry.blocked) return;
    retry.clear();
    change.mutate();
  }
  return (
    <>
      <PageHeader>{t.confirmEmailChange}</PageHeader>
      {change.isSuccess ? (
        <Alert tone="success">{labels.confirmed}</Alert>
      ) : !token ? (
        <Alert>{t.invalidLink}</Alert>
      ) : (
        <>
          <p className="page-description">{labels.confirmIntro}</p>
          <Button
            busy={change.isPending}
            disabled={retry.blocked}
            onClick={submit}
          >
            {t.confirmEmailChange}
          </Button>
          {change.isError && !retry.wait && (
            <RequestError error={change.error} onRetry={submit} />
          )}
          <RetryWait wait={retry.wait} />
        </>
      )}
      <div className="auth-links">
        <Link to="/app/settings/profile">{labels.back}</Link>
      </div>
    </>
  );
}
