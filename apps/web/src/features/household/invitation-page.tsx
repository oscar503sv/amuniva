import { apiClient, unwrap } from "@amuniva/api-client";
import { Alert, Button, Card, LoadingState } from "@amuniva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { PageHeader } from "../../layout/page-header";
import type { Profile } from "../../lib/api";
import { useI18n } from "../../lib/i18n";
import { invitationTokenStorageKey } from "../../lib/queries/household-invitations";
import { spacesKey } from "../../lib/queries/spaces";
import { RequestError } from "../../lib/request-error";
import {
  expiryText,
  householdInvitationsKey,
  householdMembersKey,
  myHouseholdInvitationsKey,
} from "./invitations";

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
    try {
      const stored = window.sessionStorage.getItem(invitationTokenStorageKey);
      if (stored) window.sessionStorage.removeItem(invitationTokenStorageKey);
      return stored ?? "";
    } catch {
      return "";
    }
  });
  const [result, setResult] = useState<"accepted" | "declined">();
  const preview = useQuery({
    queryKey: ["household-invitation-preview", token],
    enabled: !result && Boolean(token) && profile.emailVerified,
    retry: false,
    queryFn: async () => {
      return unwrap(
        await apiClient.POST("/api/v1/household-invitations/preview", {
          body: { token },
        }),
      );
    },
  });
  const respond = useMutation({
    mutationFn: async (accept: boolean) => {
      await unwrap(
        await apiClient.POST(
          accept
            ? "/api/v1/household-invitations/accept"
            : "/api/v1/household-invitations/decline",
          { body: { token } },
        ),
      );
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

  if (result) {
    return (
      <>
        <PageHeader>{t.invitationPreviewTitle}</PageHeader>
        <Alert tone="success">
          {result === "accepted" ? t.invitationAccepted : t.invitationDeclined}
        </Alert>
        <div className="auth-links">
          {result === "accepted" ? (
            <Link to="/app/household">{t.invitationGoHousehold}</Link>
          ) : (
            <Link to="/app">{t.invitationBackHome}</Link>
          )}
        </div>
      </>
    );
  }
  if (!profile.emailVerified) {
    return (
      <>
        <PageHeader>{t.invitationPreviewTitle}</PageHeader>
        <Alert>{t.invitationEmailNotVerified}</Alert>
        <div className="auth-links">
          <Link to="/app/settings/profile">{t.profileSettings}</Link>
        </div>
      </>
    );
  }
  if (!token) {
    return (
      <>
        <PageHeader>{t.invitationPreviewTitle}</PageHeader>
        <Alert>{t.invitationInvalid}</Alert>
        <div className="auth-links">
          <Link to="/app">{t.invitationBackHome}</Link>
        </div>
      </>
    );
  }
  if (preview.isPending) {
    return (
      <>
        <PageHeader>{t.invitationPreviewTitle}</PageHeader>
        <LoadingState label={t.loading} layout="card" />
      </>
    );
  }
  if (preview.isError) {
    const status =
      preview.error instanceof Error && "status" in preview.error
        ? (preview.error as { status?: number }).status
        : undefined;
    if (status === 404) {
      return (
        <>
          <PageHeader>{t.invitationPreviewTitle}</PageHeader>
          <Alert>{t.invitationInvalid}</Alert>
          <div className="auth-links">
            <Link to="/app">{t.invitationBackHome}</Link>
          </div>
        </>
      );
    }
    return (
      <>
        <PageHeader>{t.invitationPreviewTitle}</PageHeader>
        <RequestError error={preview.error} onRetry={preview.refetch} />
      </>
    );
  }
  const inviter = preview.data.inviterName ?? t.invitationUnnamedInviter;
  return (
    <>
      <PageHeader>{t.invitationPreviewTitle}</PageHeader>
      <Card>
        <h2>{preview.data.householdName}</h2>
        <p>
          {t.invitationIntro
            .replace("{inviter}", inviter)
            .replace("{household}", preview.data.householdName)}
        </p>
        <p>
          <time dateTime={preview.data.expiresAt}>
            {expiryText(locale, preview.data.expiresAt, t.invitationExpires)}
          </time>
        </p>
      </Card>
      <div className="household-actions">
        <Button
          busy={respond.isPending}
          disabled={respond.isError}
          onClick={() => respond.mutate(true)}
        >
          {t.invitationAccept}
        </Button>
        <Button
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
