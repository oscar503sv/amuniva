import { Avatar, Icon } from "@amuniva/ui";
import { VerificationResend } from "../../auth";
import { useI18n } from "../../lib/i18n";
import type { Profile } from "../../lib/api";

export function ProfileHero({
  current,
  label,
}: {
  current: Profile;
  label: string;
}) {
  const { t } = useI18n();
  const { displayName, email, avatarColor, avatarIcon, emailVerified } =
    current;
  const name = displayName?.trim();
  return (
    <div className="profile-hero">
      <div className="profile-portrait">
        <Avatar
          size="lg"
          label={label}
          displayName={displayName}
          email={email}
          icon={avatarIcon}
          color={avatarColor}
        />
      </div>
      <div className="profile-identity">
        <h2>{name || email}</h2>
        {name && name !== email && <p>{email}</p>}
        <span className="profile-verification" data-verified={emailVerified}>
          <Icon name={emailVerified ? "check" : "mail"} />
          {emailVerified ? t.verifiedEmail : t.pendingEmail}
        </span>
        {!emailVerified && <VerificationResend authenticated />}
      </div>
      <svg className="profile-garden" viewBox="0 0 320 200" aria-hidden="true">
        <circle
          cx="214"
          cy="100"
          r="95"
          stroke="var(--color-sage)"
          strokeOpacity=".35"
          fill="none"
        />
        <circle
          cx="214"
          cy="100"
          r="76"
          stroke="var(--color-sage)"
          strokeOpacity=".55"
          fill="none"
        />
        <circle cx="214" cy="100" r="57" fill="var(--color-peach)" />
        <path
          fill="var(--color-sage)"
          d="M46 200C131 191 113 117 204 128S259 93 320 95V200Z"
        />
        <path fill="var(--color-ink)" d="M0 200Q110 145 179 165T320 130V200Z" />
        <g fill="var(--color-sage)">
          <path d="M86 157Q23 153 17 95Q70 90 86 157ZM88 126Q54 82 89 46Q123 79 88 126ZM95 146Q103 94 149 93Q140 135 95 146Z" />
        </g>
        <path
          d="M89 200V74M89 165 40 114M89 150 128 112"
          fill="none"
          stroke="var(--color-ink)"
          strokeWidth="3"
          strokeLinecap="round"
        />
        <path
          d="M277 200Q241 138 277 68Q311 132 293 200Z"
          fill="var(--color-ink)"
        />
        <path
          d="m282 204-4-89m3 58-13-21m12-8 10-14"
          fill="none"
          stroke="var(--color-sage)"
          strokeWidth="2"
          strokeLinecap="round"
        />
        <path
          d="M132 54q11-3 16 6 3-10 14-11m4-13q8-2 11 4 3-7 10-8"
          stroke="var(--color-surface)"
          strokeWidth="2.5"
          strokeLinecap="round"
          fill="none"
        />
      </svg>
    </div>
  );
}
