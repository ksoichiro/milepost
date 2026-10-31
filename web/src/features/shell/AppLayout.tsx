import { Outlet, useParams } from "@tanstack/react-router";
import { Search } from "lucide-react";
import { useEffect, useState } from "react";
import { InstanceBadge } from "../../components/InstanceBadge";
import { OfflineBadge } from "../../components/OfflineBadge";
import { instanceLabel, serverVersion } from "../../lib/base";
import { ShortcutOverlay } from "../../components/ShortcutOverlay";
import { ToastHost } from "../../components/Toast";
import { TokenPrompt } from "../../components/TokenPrompt";
import { usePreferences } from "../../lib/preferences";
import { applyTheme } from "../../lib/theme";
import { ShortcutProvider, useShortcuts } from "../../lib/useShortcuts";
import { useAgentAlerts } from "../agent/agentAlerts";
import { CommandPalette } from "../palette/CommandPalette";
import { RefineIndicator } from "../refine/RefineIndicator";
import { useRefineCompletionAlerts } from "../refine/refineTracking";
import { closePalette, openPalette, usePaletteOpen } from "../palette/paletteState";
import styles from "./AppLayout.module.css";
import { ProjectMenu } from "./ProjectMenu";
import { Rail } from "./Rail";

// Rendered ahead of the routes so that its scope sits at the bottom of the
// stack: "?" works from every screen unless something above takes the key.
function GlobalShortcuts() {
  const [overlayOpen, setOverlayOpen] = useState(false);
  const paletteOpen = usePaletteOpen();
  useShortcuts([
    { keys: "?", when: "global", handler: () => setOverlayOpen(true) },
    {
      keys: "mod+k",
      when: "global",
      handler: () => (paletteOpen ? closePalette() : openPalette()),
    },
  ]);
  return <ShortcutOverlay open={overlayOpen} onOpenChange={setOverlayOpen} />;
}

export function AppLayout() {
  const { theme } = usePreferences();
  const { prefix } = useParams({ strict: false });
  useRefineCompletionAlerts();
  useAgentAlerts();

  useEffect(() => {
    applyTheme(theme);
  }, [theme]);

  return (
    <ShortcutProvider>
      <GlobalShortcuts />
      <CommandPalette />
      <div className={styles.shell}>
        <div className={styles.railSlot}>
          <Rail currentPrefix={prefix} version={serverVersion} />
        </div>
        <header className={styles.topbar}>
          <ProjectMenu currentPrefix={prefix} />
          <InstanceBadge label={instanceLabel} />
          <OfflineBadge />
          <RefineIndicator variant="topbar" />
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
          </div>
          <Outlet />
        </main>
        <ToastHost />
        <TokenPrompt />
      </div>
    </ShortcutProvider>
  );
}
