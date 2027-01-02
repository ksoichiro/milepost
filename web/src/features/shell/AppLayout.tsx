import { Outlet, useNavigate, useParams } from "@tanstack/react-router";
import { Search } from "lucide-react";
import { lazy, Suspense, useEffect } from "react";
import { useProjects, useServerVersion } from "../../api/queries";
import { UpdatedNotice } from "./UpdatedNotice";
import { InstanceBadge } from "../../components/InstanceBadge";
import { OfflineBadge } from "../../components/OfflineBadge";
import { instanceLabel, instanceTitle, isStandalone } from "../../lib/base";
import { lastProject } from "../../lib/lastVisited";
import { QueueBadge } from "../../offline/QueueBadge";
import { useOfflineSync } from "../../offline/useOfflineSync";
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
import { useFinishJobAlerts } from "../agent/useFinishJobAlerts";
import { UsageButton } from "../usage/UsageButton";
import { RefineIndicator } from "../refine/RefineIndicator";
import { WaitingSessionsIndicator } from "../agent/WaitingSessionsIndicator";
import { WorkingAgentsIndicator } from "../agent/WorkingAgentsIndicator";
import { useRefineCompletionAlerts } from "../refine/refineTracking";
import {
  closePalette,
  openCommandPalette,
  openPalette,
  setShortcutOverlayOpen,
  usePaletteOpen,
  useShortcutOverlayOpen,
} from "../palette/paletteState";
import styles from "./AppLayout.module.css";
import { useTerminalState } from "../terminal/terminalState";
import { HistoryNav } from "./HistoryNav";
import { ProjectMenu } from "./ProjectMenu";
import { Rail } from "./Rail";

// Out of the entry bundle, but always rendered (closed), so that each chunk
// loads right after the first render and is there before the first key or click.
// An open request that comes earlier is kept in paletteState and shows once the
// chunk arrives.
const CommandPalette = lazy(() =>
  import("../palette/CommandPalette").then((module) => ({ default: module.CommandPalette })),
);
const ShortcutOverlay = lazy(() =>
  import("../../components/ShortcutOverlay").then((module) => ({
    default: module.ShortcutOverlay,
  })),
);

// On first use: the terminal library is larger than the rest of the screen.
const TerminalPanel = lazy(() =>
  import("../terminal/TerminalPanel").then((module) => ({ default: module.TerminalPanel })),
);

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
  const overlayOpen = useShortcutOverlayOpen();
  const paletteOpen = usePaletteOpen();
  const navigate = useNavigate();
  useShortcuts([
    // Narrower screens ignore the preference, so flipping it there would
    // only surprise the owner the next time the window is wide.
    ...(railToggles ? [{ keys: "mod+b", when: "global" as const, handler: toggleRail }] : []),
    { keys: "?", when: "global", handler: () => setShortcutOverlayOpen(true) },
    {
      keys: "mod+k",
      when: "global",
      handler: () => (paletteOpen ? closePalette() : openPalette()),
    },
    {
      keys: "mod+shift+k",
      when: "global",
      handler: () => (paletteOpen ? closePalette() : openCommandPalette()),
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
  return (
    <Suspense fallback={null}>
      <ShortcutOverlay open={overlayOpen} onOpenChange={setShortcutOverlayOpen} />
    </Suspense>
  );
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
  const terminalOpen = useTerminalState().open;
  const iconRail = wide && railCollapsed;
  // Wider screens have no top bar to move, so the preference is ignored there.
  const barBottom = phone && topbarBottom;
  useRefineCompletionAlerts();
  useFinishJobAlerts();
  useAgentPushAlerts();
  useAppBadge();

  const { data: projects } = useProjects();
  const projectName = projects?.find((project) => project.prefix === prefix)?.name;
  // Screens outside a project (Preferences) keep the project opened last in
  // the rail and the phone menu, so leaving them is one click back to its
  // sections. Only the navigation follows it: the title and the shortcuts
  // still see no project there.
  const remembered = prefix === undefined ? lastProject() : null;
  const navPrefix =
    prefix ??
    projects?.find((project) => project.prefix === remembered && project.archived_at === null)
      ?.prefix;
  useEffect(() => {
    document.title = instanceTitle(instanceLabel, projectName, isStandalone());
  }, [projectName]);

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
      <Suspense fallback={null}>
        <CommandPalette />
      </Suspense>
      <div
        className={styles.shell}
        data-rail-collapsed={iconRail || undefined}
        data-topbar-bottom={barBottom || undefined}
      >
        <div className={styles.railSlot}>
          <Rail
            currentPrefix={navPrefix}
            version={phone ? null : serverVersion}
            collapsed={railCollapsed && wide}
            onToggle={wide ? toggleRail : undefined}
          />
        </div>
        <header className={styles.topbar}>
          {phone && (
            <HistoryNav className={styles.topbarHistory} buttonClassName={styles.iconButton} />
          )}
          <ProjectMenu
            currentPrefix={navPrefix}
            side={barBottom ? "top" : "bottom"}
            version={serverVersion}
          />
          <InstanceBadge label={instanceLabel} />
          <OfflineBadge compact={phone} />
          <QueueBadge compact={phone} />
          <WaitingSessionsIndicator variant="topbar" />
          <WorkingAgentsIndicator variant="topbar" />
          <RefineIndicator variant="topbar" />
          {phone && (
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
          <Outlet />
        </main>
        {terminalOpen && (
          <Suspense fallback={null}>
            <TerminalPanel />
          </Suspense>
        )}
        <ToastHost />
        <TokenPrompt />
      </div>
      <UpdatedNotice />
    </ShortcutProvider>
  );
}
