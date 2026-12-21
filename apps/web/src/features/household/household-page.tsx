import { useWriteMutation } from "../../lib/use-write-mutation";
import { LeaveDialog } from "../settlements/leave-dialog";
import { apiClient, unwrap } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { type DialogHandle, Button, Card, EmptyState } from "@amuniva/ui";
import {
  skipToken,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import { useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { PageHeader } from "../../layout/page-header";
import { useI18n } from "../../lib/i18n";
import { spacesKey, useHouseholdSpace } from "../../lib/queries/spaces";
import { RequestError } from "../../lib/request-error";
import { DefaultSplitCard } from "../shared-expenses/default-split-card";
import { FinanceDialogActions, FinanceDialog, QueryState } from "../finance";
import {
  AdminInvitations,
  householdMembersKey,
  MyInvitationsSection,
} from "./invitations";
import "./household.css";

type Member = ApiSchemas["HouseholdMember"];
type Editor =
  | { kind: "create" }
  | { kind: "rename"; spaceId: string; name: string }
  | { kind: "role"; spaceId: string; member: Member }
  | { kind: "remove"; spaceId: string; member: Member };

type Command =
  | { kind: "create"; name: string; key: string }
  | { kind: "rename"; spaceId: string; name: string }
  | { kind: "role"; spaceId: string; memberId: string; role: Member["role"] }
  | { kind: "remove"; spaceId: string; memberId: string };

const memberPath = "/api/v1/spaces/{spaceId}/members/{memberId}";

async function saveHousehold(command: Command) {
  switch (command.kind) {
    case "create":
      await unwrap(
        await apiClient.POST("/api/v1/households", {
          params: { header: { "Idempotency-Key": command.key } },
          body: { name: command.name },
        }),
      );
      return;
    case "rename":
      await unwrap(
        await apiClient.PATCH("/api/v1/spaces/{spaceId}", {
          params: { path: { spaceId: command.spaceId } },
          body: { name: command.name },
        }),
      );
      return;
    case "role":
      await unwrap(
        await apiClient.PATCH(memberPath, {
          params: {
            path: { spaceId: command.spaceId, memberId: command.memberId },
          },
          body: { role: command.role },
        }),
      );
      return;
    case "remove":
      await unwrap(
        await apiClient.DELETE(memberPath, {
          params: {
            path: { spaceId: command.spaceId, memberId: command.memberId },
          },
        }),
      );
  }
}

export function HouseholdPage({
  timeZone,
  emailVerified,
}: {
  timeZone: string;
  emailVerified: boolean;
}) {
  const { t, locale } = useI18n();
  const household = useHouseholdSpace();
  const [editor, setEditor] = useState<Editor>();
  const [leaving, setLeaving] = useState(false);
  const createRequest = useRef<{ name: string; key: string }>(undefined);
  const space = household.data;
  const members = useQuery({
    queryKey: [...householdMembersKey, space?.id],
    retry: false,
    queryFn: space
      ? async ({ signal }) =>
          unwrap(
            await apiClient.GET("/api/v1/spaces/{spaceId}/members", {
              params: { path: { spaceId: space.id } },
              signal,
            }),
          )
      : skipToken,
  });
  const admin = space?.role === "ADMIN";
  const dates = new Intl.DateTimeFormat(locale, {
    dateStyle: "medium",
    timeZone,
  });
  return (
    <>
      <PageHeader>{t.household}</PageHeader>
      <QueryState query={household} layout="page" />
      <MyInvitationsSection emailVerified={emailVerified} />
      {household.isSuccess && !space && (
        <EmptyState
          icon="household"
          title={t.householdEmpty}
          action={
            <Button onClick={() => setEditor({ kind: "create" })}>
              {t.householdCreate}
            </Button>
          }
        />
      )}
      {space && (
        <Card>
          <div className="household-row">
            <h2>{space.name}</h2>
            {admin && (
              <Button
                variant="secondary"
                onClick={() =>
                  setEditor({
                    kind: "rename",
                    spaceId: space.id,
                    name: space.name,
                  })
                }
              >
                {t.householdRename}
              </Button>
            )}
          </div>
          <h3>{t.householdMembers}</h3>
          <QueryState query={members} layout="list" />
          {members.isSuccess && (
            <p>
              {t.householdSlots.replace("{used}", String(members.data.length))}
            </p>
          )}
          {members.isSuccess && (
            <ul className="household-members">
              {members.data.map((member) => {
                const name = member.displayName ?? t.householdUnnamedMember;
                const roleAction =
                  member.role === "ADMIN"
                    ? t.householdDemote
                    : t.householdPromote;
                return (
                  <li className="household-row" key={member.id}>
                    <div>
                      <strong>{name}</strong>
                      <div>
                        {member.role === "ADMIN"
                          ? t.householdAdmin
                          : t.householdMember}
                      </div>
                      <time dateTime={member.joinedAt}>
                        {t.householdJoined.replace(
                          "{date}",
                          dates.format(new Date(member.joinedAt)),
                        )}
                      </time>
                    </div>
                    {admin && (
                      <div className="household-actions">
                        <Button
                          variant="secondary"
                          aria-label={`${roleAction} · ${name}`}
                          onClick={() =>
                            setEditor({
                              kind: "role",
                              spaceId: space.id,
                              member,
                            })
                          }
                        >
                          {roleAction}
                        </Button>
                        {!member.isSelf && (
                          <Button
                            variant="quiet"
                            aria-label={`${t.householdRemove} · ${name}`}
                            onClick={() =>
                              setEditor({
                                kind: "remove",
                                spaceId: space.id,
                                member,
                              })
                            }
                          >
                            {t.householdRemove}
                          </Button>
                        )}
                      </div>
                    )}
                  </li>
                );
              })}
            </ul>
          )}
        </Card>
      )}
      {space && members.isSuccess && (
        <DefaultSplitCard
          spaceId={space.id}
          members={members.data}
          admin={admin}
        />
      )}
      {admin && space && <AdminInvitations spaceId={space.id} />}
      {space && members.isSuccess && (
        <div className="shared-actions">
          <Button variant="secondary" onClick={() => setLeaving(true)}>
            {t.settlementLeave}
          </Button>
        </div>
      )}
      {space && members.isSuccess && leaving && (
        <LeaveDialog
          spaceId={space.id}
          householdName={space.name}
          lastMember={members.data.length === 1}
          lastAdmin={
            admin &&
            members.data.length > 1 &&
            !members.data.some(
              ({ isSelf, role }) => !isSelf && role === "ADMIN",
            )
          }
          onClose={() => setLeaving(false)}
        />
      )}
      {editor && (
        <HouseholdEditor
          editor={editor}
          onClose={() => setEditor(undefined)}
          onCreated={() => {
            createRequest.current = undefined;
          }}
          getCreateKey={(name) => {
            if (createRequest.current?.name !== name) {
              createRequest.current = { name, key: crypto.randomUUID() };
            }
            return createRequest.current.key;
          }}
        />
      )}
    </>
  );
}

function HouseholdEditor({
  editor,
  onClose,
  onCreated,
  getCreateKey,
}: {
  editor: Editor;
  onClose: () => void;
  onCreated: () => void;
  getCreateKey: (name: string) => string;
}) {
  const dialogRef = useRef<DialogHandle>(null);
  const { t } = useI18n();
  const client = useQueryClient();
  const nameId = useId();
  const errorId = useId();
  const [name, setName] = useState(editor.kind === "rename" ? editor.name : "");
  const [invalidName, setInvalidName] = useState(false);
  const mutation = useWriteMutation({
    mutationFn: saveHousehold,
    onSuccess: async (_, command) => {
      const invalidations = [client.invalidateQueries({ queryKey: spacesKey })];
      if (command.kind === "role" || command.kind === "remove") {
        invalidations.push(
          client.invalidateQueries({
            queryKey: [...householdMembersKey, command.spaceId],
          }),
        );
      }
      await Promise.all(invalidations);
      if (command.kind === "create") onCreated();
      dialogRef.current?.close();
    },
  });

  const nameEditor = editor.kind === "create" || editor.kind === "rename";
  const role =
    editor.kind === "role" && editor.member.role === "MEMBER"
      ? "ADMIN"
      : "MEMBER";
  const title =
    editor.kind === "create"
      ? t.householdCreate
      : editor.kind === "rename"
        ? t.householdRename
        : editor.kind === "remove"
          ? t.householdRemoveTitle
          : role === "ADMIN"
            ? t.householdPromote
            : t.householdDemote;

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (mutation.isPending) return;
    const trimmed = name.trim();
    if (
      nameEditor &&
      (!trimmed || [...trimmed].length > 80 || /\p{Cc}/u.test(name))
    ) {
      setInvalidName(true);
      return;
    }
    switch (editor.kind) {
      case "create":
        mutation.mutate({
          kind: "create",
          name: trimmed,
          key: getCreateKey(trimmed),
        });
        break;
      case "rename":
        mutation.mutate({
          kind: "rename",
          spaceId: editor.spaceId,
          name: trimmed,
        });
        break;
      case "role":
        mutation.mutate({
          kind: "role",
          spaceId: editor.spaceId,
          memberId: editor.member.id,
          role,
        });
        break;
      case "remove":
        mutation.mutate({
          kind: "remove",
          spaceId: editor.spaceId,
          memberId: editor.member.id,
        });
        break;
    }
  }

  return (
    <FinanceDialog
      ref={dialogRef}
      title={title}
      onClose={onClose}
      closeDisabled={mutation.isPending}
      focusKey={nameEditor ? undefined : editor.kind}
    >
      <form className="household-editor" onSubmit={submit}>
        {nameEditor && (
          <label className="household-editor" htmlFor={nameId}>
            {t.householdName}
            <input
              id={nameId}
              className="ui-control"
              value={name}
              disabled={mutation.isPending}
              aria-invalid={invalidName || undefined}
              aria-describedby={invalidName ? errorId : undefined}
              onChange={(event) => {
                setName(event.target.value);
                setInvalidName(false);
                mutation.reset();
              }}
            />
          </label>
        )}
        {invalidName && (
          <p id={errorId} role="alert">
            {t.householdNameInvalid}
          </p>
        )}
        {editor.kind === "remove" && (
          <p>
            {t.householdRemoveConfirm.replace(
              "{name}",
              editor.member.displayName ?? t.householdUnnamedMember,
            )}
          </p>
        )}
        {editor.kind === "role" && (
          <p>{editor.member.displayName ?? t.householdUnnamedMember}</p>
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
            variant={editor.kind === "remove" ? "danger" : "primary"}
          >
            {editor.kind === "rename"
              ? t.householdSave
              : editor.kind === "remove"
                ? t.householdRemove
                : title}
          </Button>
        </FinanceDialogActions>
      </form>
    </FinanceDialog>
  );
}
