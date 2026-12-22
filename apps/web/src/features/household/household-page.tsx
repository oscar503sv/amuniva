import { SpacePlan } from "../space-plan";
import { Link } from "@tanstack/react-router";
import { HouseholdBanner } from "./household-banner";
import { MemberMark } from "../../layout/member-mark";
import {
  useHouseholdMembers,
  membersKey,
} from "../../lib/queries/household-members";
import { saveHousehold } from "../../lib/commands/households";
import { useWriteMutation } from "../../lib/use-write-mutation";
import { LeaveDialog } from "../settlements";
import type { ApiSchemas } from "@amuniva/api-client";
import {
  type DialogHandle,
  LoadingState,
  Button,
  Card,
  EmptyState,
  Icon,
} from "@amuniva/ui";
import { useQueryClient } from "@tanstack/react-query";
import { lazy, Suspense, useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { PageHeader } from "../../layout/page-header";
import { useI18n } from "../../lib/i18n";
import { spacePlanKey, useSpacePlan } from "../../lib/queries/plan";
import { spacesKey, useHouseholdSpace } from "../../lib/queries/spaces";
import { RequestError } from "../../lib/request-error";
import { DefaultSplitCard } from "../shared-expenses";
import { FinanceDialogActions, FinanceDialog, QueryState } from "../finance";
import { AdminInvitations, MyInvitationsSection } from "./invitations";
import "./household.css";

const HouseholdGoals = lazy(() => import("./household-goals"));

type Member = ApiSchemas["HouseholdMember"];
type Editor =
  | { kind: "create" }
  | { kind: "rename"; spaceId: string; name: string }
  | { kind: "role"; spaceId: string; member: Member }
  | { kind: "remove"; spaceId: string; member: Member };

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
  const [showGoals, setShowGoals] = useState(false);
  const [leaving, setLeaving] = useState(false);
  const createRequest = useRef<{ name: string; key: string }>(undefined);
  const space = household.data;
  const members = useHouseholdMembers(space?.id);
  const plan = useSpacePlan(space?.id, space?.role);
  const admin = space?.role === "ADMIN";
  const dates = new Intl.DateTimeFormat(locale, {
    dateStyle: "medium",
    timeZone,
  });
  return (
    <div className="shared-page household-page">
      <PageHeader
        actions={
          <div className="household-private">
            <span id="household-private-destination">
              {t.householdPrivateAction}
            </span>
            <Link
              to="/app/movements/new"
              className="ui-button ui-button--secondary"
              aria-describedby="household-private-destination"
            >
              <span className="ui-button__label">
                <Icon name="lock" />
                {t.newMovement}
              </span>
            </Link>
          </div>
        }
      >
        {t.household}
      </PageHeader>
      <QueryState query={household} layout="page" />
      <MyInvitationsSection emailVerified={emailVerified} />
      {household.isSuccess && !space && (
        <EmptyState
          icon="household"
          title={t.householdEmpty}
          action={
            <Button icon="plus" onClick={() => setEditor({ kind: "create" })}>
              {t.householdCreate}
            </Button>
          }
        />
      )}
      {space && (
        <HouseholdBanner
          name={space.name}
          onRename={
            admin
              ? () =>
                  setEditor({
                    kind: "rename",
                    spaceId: space.id,
                    name: space.name,
                  })
              : undefined
          }
        />
      )}
      {space && (
        <Card className="household-settings">
          <h3>
            <Button
              variant="secondary"
              icon="star"
              aria-expanded={showGoals}
              aria-controls="household-goals"
              onClick={() => setShowGoals(!showGoals)}
            >
              {t.householdGoals}
            </Button>
          </h3>
          <div id="household-goals" hidden={!showGoals}>
            {showGoals && (
              <Suspense
                fallback={<LoadingState layout="list" label={t.loading} />}
              >
                <HouseholdGoals
                  key={space.id}
                  home={space.id}
                  timeZone={timeZone}
                />
              </Suspense>
            )}
          </div>
        </Card>
      )}
      {space && (
        <div className="household-grid">
          <Card className="household-roster">
            <div className="household-row">
              <h3>{t.householdMembers}</h3>
              {!space.planLimitsEnforced && !plan && members.isSuccess && (
                <p className="shared-chip shared-chip--ok">
                  <Icon name="household" />
                  {t.householdSlots.replace(
                    "{used}",
                    String(members.data.length),
                  )}
                </p>
              )}
            </div>
            {plan && <SpacePlan plan={plan} includeInvitations={admin} />}
            <QueryState query={members} layout="list" />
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
                      <div className="household-person">
                        <MemberMark name={name} />
                        <div>
                          <strong>{name}</strong>
                          {member.isSelf && <small> · {t.sharedYou}</small>}
                          <div className="household-role">
                            <Icon
                              name={
                                member.role === "ADMIN" ? "star" : "profile"
                              }
                            />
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
          <div className="household-settings">
            {members.isSuccess && (
              <DefaultSplitCard
                spaceId={space.id}
                members={members.data}
                admin={admin}
              />
            )}
            {admin && <AdminInvitations spaceId={space.id} />}
            {members.isSuccess && (
              <Card className="household-exit">
                <h3>{t.householdParticipation}</h3>
                <p id="household-exit-hint">{t.householdExitHint}</p>
                <Button
                  icon="logout"
                  variant="secondary"
                  aria-describedby="household-exit-hint"
                  onClick={() => setLeaving(true)}
                >
                  {t.settlementLeave}
                </Button>
              </Card>
            )}
          </div>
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
    </div>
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
            queryKey: membersKey(command.spaceId),
          }),
        );
      }
      if (command.kind === "remove") {
        invalidations.push(
          client.invalidateQueries({ queryKey: spacePlanKey(command.spaceId) }),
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
      <form className="household-editor planning-form" onSubmit={submit}>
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
