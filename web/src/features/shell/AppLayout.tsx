import { Outlet, useNavigate, useParams } from "@tanstack/react-router";
import { PanelLeftOpen, Search } from "lucide-react";
import { useEffect, useState } from "react";
import { useServerVersion } from "../../api/queries";
import { UpdatedNotice } from "./UpdatedNotice";
import { InstanceBadge } from "../../components/InstanceBadge";
import { OfflineBadge } from "../../components/OfflineBadge";
import { instanceLabel } from "../../lib/base";
import { QueueBadge } from "../../offline/QueueBadge";
import { useOfflineSync } from "../../offline/useOfflineSync";
import { ShortcutOverlay } from "../../components/ShortcutOverlay";
import { ToastHost } from "../../components/Toast";
import { TokenPrompt } from "../../components/TokenPrompt";
import { getPreferences, setPreferences, usePreferences } from "../../lib/preferences";
import { applyFonts } from "../../lib/fonts";
import { useFontStylesheets } from "../../lib/useFontStylesheets";
import { followTheme } from "../../lib/theme";
import { ShortcutProvider, useShortcuts } from "../../lib/useShortcuts";
import { useAppBadge } from "../../lib/useAppBadge";
import { useViewport } from "../../lib/useViewport";
import { useAgentPushAlerts } from "../agent/agentPushAlerts";
import { CommandPalette } from "../palette/CommandPalette";
import { useFinishJobAlerts } from "../agent/useFinishJobAlerts";
import { UsageButton } from "../usage/UsageButton";
import { RefineIndicator } from "../refine/RefineIndicator";
import { WaitingSessionsIndicator } from "../agent/WaitingSessionsIndicator";
import { WorkingAgentsIndicator } from "../agent/WorkingAgentsIndicator";
import { useRefineCompletionAlerts } from "../refine/refineTracking";
import { closePalette, openPalette, usePaletteOpen } from "../palette/paletteState";
import styles from "./AppLayout.module.css";
import { HistoryNav } from "./HistoryNav";
import { ProjectMenu } from "./ProjectMenu";
import { Rail } from "./Rail";

function toggleRail() {
  setPreferences({ railCollapsed: !getPreferences().railCollapsed });
}

// Rendered ahead of the routes so that its scope sits at the bottom of the
// stack: "?" works from every screen unless something above takes the key.
function GlobalShortcuts({
  railToggles,
  prefix,
}: {
  railToggles: boolean;
  prefix: string | undefined;
}) {
  const [overlayOpen, setOverlayOpen] = useState(false);
  const paletteOpen = usePaletteOpen();
  const navigate = useNavigate();
  useShortcuts([
    // Narrower screens ignore the preference, so flipping it there would
    // only surprise the owner the next time the window is wide.
    ...(railToggles ? [{ keys: "mod+b", when: "global" as const, handler: toggleRail }] : []),
    { keys: "?", when: "global", handler: () => setOverlayOpen(true) },
    {
      keys: "mod+k",
      when: "global",
      handler: () => (paletteOpen ? closePalette() : openPalette()),
    },
    // The new-chat form of the project on screen; outside a project there is
    // nothing to ask about.
    ...(prefix === undefined
      ? []
      : [
          {
            keys: "shift+q",
            when: "global" as const,
            handler: () =>
              void navigate({ to: "/p/$prefix/ask", params: { prefix }, search: { new: true } }),
          },
        ]),
  ]);
  return <ShortcutOverlay open={overlayOpen} onOpenChange={setOverlayOpen} />;
}

export function AppLayout() {
  const {
    theme,
    palette,
    importedPalettes,
    railCollapsed,
    topbarBottom,
    fontSans,
    fontMono,
    fontSize,
    fontSansUrl,
    fontMonoUrl,
  } = usePreferences();
  const { prefix } = useParams({ strict: false });
  useOfflineSync();
  const viewport = useViewport();
  const wide = viewport === "desktop";
  const phone = viewport === "phone";
  const serverVersion = useServerVersion();
  const railHidden = wide && railCollapsed;
  // Wider screens have no top bar to move, so the preference is ignored there.
  const barBottom = phone && topbarBottom;
  useRefineCompletionAlerts();
  useFinishJobAlerts();
  useAgentPushAlerts();
  useAppBadge();

  useEffect(
    () => followTheme(theme, palette, importedPalettes),
    [theme, palette, importedPalettes],
  );

  useEffect(() => {
    applyFonts({ fontSans, fontMono, fontSize, fontSansUrl, fontMonoUrl });
  }, [fontSans, fontMono, fontSize, fontSansUrl, fontMonoUrl]);

  useFontStylesheets({ fontSansUrl, fontMonoUrl });

  return (
    <ShortcutProvider>
      <GlobalShortcuts railToggles={wide} prefix={prefix} />
      <CommandPalette />
      <div
        className={styles.shell}
        data-rail-hidden={railHidden || undefined}
        data-topbar-bottom={barBottom || undefined}
      >
        {railHidden ? (
          <div className={styles.floating}>
            <button
              type="button"
              className={styles.showRail}
              aria-label="Show sidebar"
              title="Show sidebar (⌘B)"
              onClick={toggleRail}
            >
              <PanelLeftOpen size={16} aria-hidden />
            </button>
            <HistoryNav className={styles.floatingHistory} buttonClassName={styles.showRail} />
          </div>
        ) : (
          <div className={styles.railSlot}>
            <Rail
              currentPrefix={prefix}
              version={phone ? null : serverVersion}
              onHide={wide ? toggleRail : undefined}
            />
          </div>
        )}
        <header className={styles.topbar}>
          {phone && (
            <HistoryNav className={styles.topbarHistory} buttonClassName={styles.iconButton} />
          )}
          <ProjectMenu currentPrefix={prefix} side={barBottom ? "top" : "bottom"} />
          {phone && serverVersion !== null && (
            <span className={styles.version} data-testid="server-version">
              {serverVersion}
            </span>
          )}
          <InstanceBadge label={instanceLabel} />
          <OfflineBadge />
          <QueueBadge />
          <WaitingSessionsIndicator variant="topbar" />
          <WorkingAgentsIndicator variant="topbar" />
          <RefineIndicator variant="topbar" />
          {(phone || railHidden) && (
            <UsageButton className={styles.iconButton} side={barBottom ? "top" : "bottom"} />
          )}
          <button
            type="button"
            className={styles.iconButton}
            aria-label="Search"
            onClick={openPalette}
          >
            <Search size={18} aria-hidden />
          </button>
        </header>
        <main className={styles.main}>
          <div className={styles.status}>
            <InstanceBadge label={instanceLabel} />
            <OfflineBadge />
            <QueueBadge />
          </div>
          <Outlet />
        </main>
        <ToastHost />
        <TokenPrompt />
      </div>
      <UpdatedNotice />
    </ShortcutProvider>
  );
}
