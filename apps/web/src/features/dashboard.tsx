import { Avatar, Card, Icon } from "@amuniva/ui";
import { PageHeader } from "../layout/page-header";
import { useI18n } from "../lib/i18n";
import { useCurrentProfile } from "../router";
import { Overview } from "./overview";
import { FormerBalances } from "./settlements/balances";

export function Dashboard() {
  const profile = useCurrentProfile();
  const { t } = useI18n();
  return (
    <>
      <PageHeader>
        {profile.displayName
          ? t.profileGreeting.replace("{name}", () => profile.displayName ?? "")
          : t.personal}
      </PageHeader>
      <div className="dashboard-grid">
        <Card className="overview-card">
          <h2>{t.overview}</h2>
          <Overview
            timeZone={profile.timeZone}
            remindersEnabled={profile.remindersEnabled !== false}
          />
        </Card>
        <Card className="profile-card">
          <h2>
            <Avatar
              displayName={profile.displayName}
              email={profile.email}
              icon={profile.avatarIcon}
              color={profile.avatarColor}
            />
            {t.profile}
          </h2>
          {profile.displayName && (
            <p>
              <strong>{profile.displayName}</strong>
            </p>
          )}
          <p>{profile.email}</p>
          <p className="email-status" data-verified={profile.emailVerified}>
            <Icon name={profile.emailVerified ? "check" : "mail"} />
            {profile.emailVerified ? t.verifiedEmail : t.pendingEmail}
          </p>
          <dl>
            <dt>{t.timeZone}</dt>
            <dd>{profile.timeZone}</dd>
          </dl>
        </Card>
      </div>
      <FormerBalances timeZone={profile.timeZone} />
    </>
  );
}
