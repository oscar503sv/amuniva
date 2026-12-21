import {
  respondToInvitation,
  inviteMember,
  cancelInvitation,
  resendInvitation,
} from "../../lib/commands/households";
import {
  listInvitations,
  householdInvitationsKey,
  invitationsKey,
  myHouseholdInvitationsKey,
  useMyHouseholdInvitations,
} from "../../lib/queries/household-invitations";
import { useWriteMutation } from "../../lib/use-write-mutation";
import {
  adminInvitationsAnchor,
  myInvitationsAnchor,
} from "./invitation-anchors";
import type { ApiSchemas } from "@amuniva/api-client";
import { type DialogHandle, Alert, Button, Card } from "@amuniva/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { useI18n } from "../../lib/i18n";
import { AnchorHeading } from "./anchor-heading";
import { householdMembersKey } from "../../lib/queries/household-members";
import { spacesKey } from "../../lib/queries/spaces";
import { RequestError } from "../../lib/request-error";
import { FinanceDialogActions, FinanceDialog, QueryState } from "../finance";
import "./household.css";

type Invitation = ApiSchemas["HouseholdInvitation"];
type PendingInvitation = ApiSchemas["PendingHouseholdInvitation"];

export { householdMembersKey };
export { householdInvitationsKey };
export { myHouseholdInvitationsKey };
export function expiryText(
  locale: string,
  expiresAt: string,
  template: string,
): string {
  const diff = new Date(expiresAt).getTime() - Date.now();
  const format = new Intl.RelativeTimeFormat(locale, { numeric: "always" });
  if (diff >= 86_400_000) {
    return template.replace(
      "{relative}",
      format.format(Math.max(1, Math.ceil(diff / 86_400_000)), "day"),
    );
  }
  if (diff >= 3_600_000) {
    return template.replace(
      "{relative}",
      format.format(Math.max(1, Math.ceil(diff / 3_600_000)), "hour"),
    );
  }
  return template.replace(
    "{relative}",
    format.format(Math.max(1, Math.ceil(diff / 60_000)), "minute"),
  );
}

type AdminEditor =
  { kind: "invite" } | { kind: "revoke"; invitation: Invitation };

export function AdminInvitations({ spaceId }: { spaceId: string }) {
  const { t } = useI18n();
  const client = useQueryClient();
  const [editor, setEditor] = useState<AdminEditor>();
  const invitations = useQuery({
    queryKey: invitationsKey(spaceId),
    retry: false,
    queryFn: async ({ signal }) => listInvitations(spaceId, signal),
  });
  async function refresh() {
    await client.invalidateQueries({
      queryKey: invitationsKey(spaceId),
    });
  }
  return (
    <div id={adminInvitationsAnchor}>
      <Card className="household-invitations">
        <div className="household-row">
          <AnchorHeading anchor={adminInvitationsAnchor}>
            {t.invitationSection}
          </AnchorHeading>
          <Button
            icon="userPlus"
            variant="secondary"
            onClick={() => setEditor({ kind: "invite" })}
          >
            {t.invitationInvite}
          </Button>
        </div>
        <QueryState query={invitations} layout="list" />
        {invitations.isSuccess && invitations.data.length === 0 && (
          <p>{t.invitationPendingEmpty}</p>
        )}
        {invitations.isSuccess && invitations.data.length > 0 && (
          <>
            <h4>{t.invitationPending}</h4>
            <ul className="household-invitations-list">
              {invitations.data.map((invitation) => (
                <AdminInvitationRow
                  key={invitation.id}
                  spaceId={spaceId}
                  invitation={invitation}
                  onRevoke={() => setEditor({ kind: "revoke", invitation })}
                  onChanged={refresh}
                />
              ))}
            </ul>
          </>
        )}
        {editor && (
          <InvitationEditor
            editor={editor}
            spaceId={spaceId}
            onClose={() => setEditor(undefined)}
            onChanged={refresh}
          />
        )}
      </Card>
    </div>
  );
}

function AdminInvitationRow({
  spaceId,
  invitation,
  onRevoke,
  onChanged,
}: {
  spaceId: string;
  invitation: Invitation;
  onRevoke: () => void;
  onChanged: () => Promise<void>;
}) {
  const { t, locale } = useI18n();
  const resend = useWriteMutation({
    mutationFn: async () => {
      await resendInvitation(spaceId, invitation.id);
    },
    onSuccess: onChanged,
  });
  return (
    <li>
      <div>
        <strong>{invitation.email}</strong>
        <div>
          <time dateTime={invitation.expiresAt}>
            {expiryText(locale, invitation.expiresAt, t.invitationExpires)}
          </time>
        </div>
      </div>
      <div className="household-actions">
        <Button
          icon="mail"
          variant="secondary"
          busy={resend.isPending}
          disabled={resend.isError}
          aria-label={`${t.invitationResend} · ${invitation.email}`}
          onClick={() => resend.mutate()}
        >
          {t.invitationResend}
        </Button>
        <Button
          icon="close"
          variant="quiet"
          aria-label={`${t.invitationRevoke} · ${invitation.email}`}
          onClick={onRevoke}
        >
          {t.invitationRevoke}
        </Button>
      </div>
      {resend.isError && (
        <RequestError
          error={resend.error}
          busy={resend.isPending}
          onRetry={() => resend.mutate()}
        />
      )}
    </li>
  );
}

function InvitationEditor({
  editor,
  spaceId,
  onClose,
  onChanged,
}: {
  editor: AdminEditor;
  spaceId: string;
  onClose: () => void;
  onChanged: () => Promise<void>;
}) {
  const dialogRef = useRef<DialogHandle>(null);
  const { t } = useI18n();
  const client = useQueryClient();
  const emailId = useId();
  const errorId = useId();
  const [email, setEmail] = useState("");
  const [invalidEmail, setInvalidEmail] = useState(false);
  type Invite = { email: string; key: string };
  const request = useRef<Invite>(undefined);
  const mutation = useWriteMutation({
    mutationFn: async (command: Invite | { invitationId: string }) => {
      if ("invitationId" in command) {
        await cancelInvitation(spaceId, command.invitationId);
        return;
      }
      await inviteMember(spaceId, command.email, command.key);
    },
    onSuccess: async () => {
      request.current = undefined;
      await Promise.all([
        onChanged(),
        client.invalidateQueries({
          queryKey: invitationsKey(spaceId),
        }),
      ]);
      dialogRef.current?.close();
    },
  });
  const revoke = editor.kind === "revoke";

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (mutation.isPending) return;
    if (revoke) {
      mutation.mutate({ invitationId: editor.invitation.id });
      return;
    }
    const trimmed = email.trim();
    if (
      !trimmed ||
      trimmed.length > 254 ||
      !/^[^@\s]+@[^@\s]+$/u.test(trimmed)
    ) {
      setInvalidEmail(true);
      return;
    }
    if (request.current?.email !== trimmed) {
      request.current = { email: trimmed, key: crypto.randomUUID() };
    }
    mutation.mutate(request.current);
  }

  return (
    <FinanceDialog
      ref={dialogRef}
      title={revoke ? t.invitationRevokeTitle : t.invitationInvite}
      onClose={onClose}
      closeDisabled={mutation.isPending}
      focusKey={revoke ? "revoke" : undefined}
    >
      <form className="household-editor planning-form" onSubmit={submit}>
        {!revoke && (
          <label className="household-editor" htmlFor={emailId}>
            {t.invitationEmail}
            <input
              id={emailId}
              className="ui-control"
              type="email"
              autoComplete="email"
              value={email}
              disabled={mutation.isPending}
              aria-invalid={invalidEmail || undefined}
              aria-describedby={invalidEmail ? errorId : undefined}
              onChange={(event) => {
                setEmail(event.target.value);
                setInvalidEmail(false);
                mutation.reset();
              }}
            />
          </label>
        )}
        {invalidEmail && (
          <p id={errorId} role="alert">
            {t.invitationEmailInvalid}
          </p>
        )}
        {revoke && (
          <p>
            {t.invitationRevokeConfirm.replace(
              "{email}",
              editor.invitation.email,
            )}
          </p>
        )}
        {mutation.isError && (
          <RequestError
            error={mutation.error}
            busy={mutation.isPending}
            onRetry={() => {
              if (mutation.variables) mutation.mutate(mutation.variables);
            }}
          />
        )}
        <FinanceDialogActions>
          <Button
            type="submit"
            busy={mutation.isPending}
            disabled={mutation.isError}
            variant={revoke ? "danger" : "primary"}
          >
            {revoke ? t.invitationRevoke : t.invitationInvite}
          </Button>
        </FinanceDialogActions>
      </form>
    </FinanceDialog>
  );
}

export function MyInvitationsSection({
  emailVerified,
}: {
  emailVerified: boolean;
}) {
  const { t } = useI18n();
  const client = useQueryClient();
  const [result, setResult] = useState<"accepted" | "declined">();
  const invitations = useMyHouseholdInvitations(emailVerified);
  async function refresh() {
    await Promise.all([
      client.invalidateQueries({ queryKey: spacesKey }),
      client.invalidateQueries({ queryKey: householdMembersKey }),
      client.invalidateQueries({ queryKey: householdInvitationsKey }),
      client.invalidateQueries({ queryKey: myHouseholdInvitationsKey }),
    ]);
  }
  if (!emailVerified) return null;
  if (invitations.isPending || invitations.isError)
    return <QueryState query={invitations} layout="list" />;
  if (!invitations.data?.length) {
    return result ? (
      <Alert tone="success">
        {t[result === "accepted" ? "invitationAccepted" : "invitationDeclined"]}
      </Alert>
    ) : null;
  }
  return (
    <div id={myInvitationsAnchor}>
      <Card className="household-invitations">
        <p role="status">{t.myInvitationsNotice}</p>
        <AnchorHeading anchor={myInvitationsAnchor}>
          {t.myInvitations}
        </AnchorHeading>
        {result && (
          <Alert tone="success">
            {
              t[
                result === "accepted"
                  ? "invitationAccepted"
                  : "invitationDeclined"
              ]
            }
          </Alert>
        )}
        <ul className="household-invitations-list">
          {invitations.data.map((invitation) => (
            <MyInvitationRow
              key={invitation.id}
              invitation={invitation}
              onChanged={refresh}
              onResult={setResult}
            />
          ))}
        </ul>
      </Card>
    </div>
  );
}

function MyInvitationRow({
  invitation,
  onChanged,
  onResult,
}: {
  invitation: PendingInvitation;
  onChanged: () => Promise<void>;
  onResult: (result: "accepted" | "declined") => void;
}) {
  const { t, locale } = useI18n();
  const mutation = useWriteMutation({
    mutationFn: async (accept: boolean) => {
      await respondToInvitation(invitation.id, accept);
      return accept;
    },
    onSuccess: async (accept) => {
      onResult(accept ? "accepted" : "declined");
      await onChanged();
    },
  });
  return (
    <li>
      <div>
        <strong>{invitation.householdName}</strong>
        <div>{invitation.inviterName ?? t.invitationUnnamedInviter}</div>
        <time dateTime={invitation.expiresAt}>
          {expiryText(locale, invitation.expiresAt, t.invitationExpires)}
        </time>
      </div>
      <div className="household-actions">
        <Button
          icon="check"
          busy={mutation.isPending}
          disabled={mutation.isError}
          onClick={() => mutation.mutate(true)}
        >
          {t.invitationAccept}
        </Button>
        <Button
          icon="close"
          variant="quiet"
          disabled={mutation.isPending || mutation.isError}
          onClick={() => mutation.mutate(false)}
        >
          {t.invitationDecline}
        </Button>
      </div>
      {mutation.isError && (
        <RequestError
          error={mutation.error}
          busy={mutation.isPending}
          onRetry={() => {
            if (mutation.variables !== undefined)
              mutation.mutate(mutation.variables);
          }}
        />
      )}
    </li>
  );
}
