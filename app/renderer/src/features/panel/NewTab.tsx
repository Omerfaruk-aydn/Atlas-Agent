// The page of a blank browser tab: sites to go to. The panel's tools live on
// the panel's own home page (PanelHome).

import { useMemo } from "react";
import { t } from "../../lib/i18n";
import { suggestedSites } from "../../lib/panel";
import { usePanel } from "../../stores/panel";
import { SiteFavicon } from "./SiteIcon";

export function NewTab({ onOpen }: { onOpen(url: string): void }) {
  const recent = usePanel((s) => s.recent);
  const sites = useMemo(() => suggestedSites(recent, 4), [recent]);
  return (
    <div className="newtab browser-newtab">
      <div className="newtab-body">
        <h2 className="newtab-heading">{t("panel.suggested")}</h2>
        <div className="site-grid">
          {sites.map((site) => (
            <button key={site.host} type="button" className="site-tile" title={site.url} onClick={() => onOpen(site.url)}>
              <span className="site-tile-icon">
                <SiteFavicon host={site.host} />
              </span>
              <span className="site-tile-name">{site.title}</span>
            </button>
          ))}
        </div>
      </div>
    </div>
  );
}
