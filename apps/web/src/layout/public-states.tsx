import { Icon, LoadingState } from "@amuniva/ui";
import { Link, useRouter } from "@tanstack/react-router";
import { useI18n } from "../lib/i18n";
import { ChunkError, PageLoadError } from "../lib/lazy-page";
import { RequestError } from "../lib/request-error";
import { PageHeader } from "./page-header";
import { PublicLayout } from "./public-layout";

export function NotFound() {
  const { t } = useI18n();
  return (
    <PublicLayout>
      <span className="public-code" aria-hidden="true">
        404
      </span>
      <PageHeader>{t.notFound}</PageHeader>
      <p className="page-description">{t.notFoundIntro}</p>
      <Link className="ui-button ui-button--primary" to="/">
        <span className="ui-button__label">
          <Icon name="home" />
          {t.home}
        </span>
      </Link>
    </PublicLayout>
  );
}

export function ProfilePending() {
  const { t } = useI18n();
  return (
    <PublicLayout>
      <h1>{t.personal}</h1>
      <LoadingState layout="form" label={t.loading} />
    </PublicLayout>
  );
}

function PublicError({ error }: { error: unknown }) {
  const router = useRouter();
  if (error instanceof ChunkError) return <PageLoadError error={error} />;
  return <RequestError error={error} onRetry={() => router.invalidate()} />;
}

export function ProfileError({ error }: { error: unknown }) {
  const { t } = useI18n();
  return (
    <PublicLayout>
      <PageHeader>{t.personal}</PageHeader>
      <PublicError error={error} />
      {!(error instanceof ChunkError) && (
        <div className="auth-links">
          <Link to="/login">{t.login}</Link>
        </div>
      )}
    </PublicLayout>
  );
}

export function InvitationError({ error }: { error: unknown }) {
  const { t } = useI18n();
  return (
    <>
      <PageHeader back="home">{t.invitationPreviewTitle}</PageHeader>
      <PublicError error={error} />
    </>
  );
}
