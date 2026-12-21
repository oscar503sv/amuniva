import {
  respondWithToken,
  previewInvitation,
} from "../../lib/commands/households";
import {
  invitationPreviewKey,
  consumeInvitationToken,
} from "../../lib/queries/household-invitations";
import { useWriteMutation } from "../../lib/use-write-mutation";
import { Alert, Button, Icon, LoadingState } from "@amuniva/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { type ReactNode, useState } from "react";
import { BackLink } from "../../layout/back-link";
import { errorStatus } from "../../lib/errors";
import { PageHeader } from "../../layout/page-header";
import type { Profile } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { spacesKey } from "../../lib/queries/spaces";
import { RequestError } from "../../lib/request-error";
import {
  expiryText,
  householdInvitationsKey,
  householdMembersKey,
  myHouseholdInvitationsKey,
} from "./invitations";
import "./invitation-page.css";

export function HouseholdInvitationPage({
  profile,
  getToken,
  clearToken,
}: {
  profile: Profile;
  getToken?: () => string | undefined;
  clearToken?: () => void;
}) {
  const { t, locale } = useI18n();
  const client = useQueryClient();
  const [token] = useState(() => {
    const memory = getToken?.();
    if (memory) return memory;
    return consumeInvitationToken();
  });
  const [result, setResult] = useState<"accepted" | "declined">();
  const preview = useQuery({
    queryKey: invitationPreviewKey(token),
    enabled: !result && Boolean(token) && profile.emailVerified,
    retry: false,
    queryFn: async () => {
      return previewInvitation(token);
    },
  });
  const respond = useWriteMutation({
    mutationFn: async (accept: boolean) => {
      await respondWithToken(token, accept);
      return accept;
    },
    onSuccess: async (accept) => {
      clearToken?.();
      setResult(accept ? "accepted" : "declined");
      await Promise.all([
        client.invalidateQueries({ queryKey: spacesKey }),
        client.invalidateQueries({ queryKey: householdMembersKey }),
        client.invalidateQueries({ queryKey: householdInvitationsKey }),
        client.invalidateQueries({ queryKey: myHouseholdInvitationsKey }),
      ]);
    },
  });

  let content: ReactNode;
  if (result) {
    content = (
      <>
        <Alert tone="success">
          {result === "accepted" ? t.invitationAccepted : t.invitationDeclined}
        </Alert>
        {result === "accepted" && (
          <Link className="ui-button ui-button--primary" to="/app/household">
            <span className="ui-button__label">
              <Icon name="home" />
              {t.invitationGoHousehold}
            </span>
          </Link>
        )}
      </>
    );
  } else if (!profile.emailVerified) {
    content = (
      <>
        <Alert>{t.invitationEmailNotVerified}</Alert>
        <Link
          className="ui-button ui-button--secondary"
          to="/app/settings/profile"
        >
          <span className="ui-button__label">
            <Icon name="profile" />
            {t.profileSettings}
          </span>
        </Link>
      </>
    );
  } else if (!token || errorStatus(preview.error) === 404) {
    // A used, expired or inaccessible invitation has the same public response.
    content = (
      <>
        <Alert>{t.invitationInvalid}</Alert>
        <p className="page-description">{t.invitationRequestNew}</p>
      </>
    );
  } else if (preview.isPending) {
    content = <LoadingState label={t.loading} layout="card" />;
  } else if (preview.isError) {
    content = <RequestError error={preview.error} onRetry={preview.refetch} />;
  } else {
    const inviter = preview.data.inviterName ?? t.invitationUnnamedInviter;
    content = (
      <>
        <div className="invitation-preview">
          <Icon name="home" />
          <p>{t.invitationIntro.replace("{inviter}", () => inviter)}</p>
          <h2>{preview.data.householdName}</h2>
          <time dateTime={preview.data.expiresAt}>
            <Icon name="clock" />
            {expiryText(locale, preview.data.expiresAt, t.invitationExpires)}
          </time>
        </div>
        <div className="invitation-actions">
          <Button
            icon="check"
            busy={respond.isPending}
            disabled={respond.isError}
            onClick={() => respond.mutate(true)}
          >
            {t.invitationAccept}
          </Button>
          <Button
            icon="close"
            variant="quiet"
            disabled={respond.isPending || respond.isError}
            onClick={() => respond.mutate(false)}
          >
            {t.invitationDecline}
          </Button>
        </div>
        {respond.isError && (
          <RequestError
            error={respond.error}
            busy={respond.isPending}
            onRetry={() => {
              if (respond.variables !== undefined)
                respond.mutate(respond.variables);
            }}
          />
        )}
      </>
    );
  }

  return (
    <div className="invitation-page">
      <PageHeader key={result}>{t.invitationPreviewTitle}</PageHeader>
      {content}
      <div className="auth-links">
        <BackLink destination="home" />
      </div>
    </div>
  );
}
