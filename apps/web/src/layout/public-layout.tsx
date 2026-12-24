import { LegalLinks } from "./legal-links";
import { SkipLink } from "@amuniva/ui";
import { useLocation } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { Landscape } from "../landscape";
import { useI18n } from "../lib/i18n";
import { Brand } from "./brand";
import { RouteTitle } from "./route-title";
import { SiteFooter } from "./site-footer";
import "./public-layout.css";

export function PublicLayout({ children }: { children: ReactNode }) {
  const { t } = useI18n();
  const pathname = useLocation({ select: (location) => location.pathname });
  return (
    <div className="public-layout">
      <SkipLink label={t.skip} />
      <main className="public-main" id="main-content" tabIndex={-1}>
        <div className="public-card">
          <Brand />
          <div key={pathname} className="public-content">
            {children}
          </div>
        </div>
        <div className="public-intro">
          <div className="public-copy">
            <p className="tagline">
              {t.tagline} <span>{t.taglineEnd}</span>
            </p>
            <p>{t.intro}</p>
          </div>
          <Landscape />
        </div>
      </main>
      <SiteFooter>
        <LegalLinks />
      </SiteFooter>
    </div>
  );
}

export function TitledPublicLayout({ children }: { children: ReactNode }) {
  return (
    <>
      <RouteTitle />
      <PublicLayout>{children}</PublicLayout>
    </>
  );
}
