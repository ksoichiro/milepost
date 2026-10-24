import { Outlet, useParams } from "@tanstack/react-router";
import { Search } from "lucide-react";
import { useEffect } from "react";
import { OfflineBadge } from "../../components/OfflineBadge";
import { ToastHost } from "../../components/Toast";
import { TokenPrompt } from "../../components/TokenPrompt";
import { usePreferences } from "../../lib/preferences";
import { applyTheme } from "../../lib/theme";
import { openPalette } from "../palette/paletteState";
import styles from "./AppLayout.module.css";
import { ProjectMenu } from "./ProjectMenu";
import { Rail } from "./Rail";

export function AppLayout() {
  const { theme } = usePreferences();
  const { prefix } = useParams({ strict: false });

  useEffect(() => {
    applyTheme(theme);
  }, [theme]);

  return (
    <div className={styles.shell}>
      <div className={styles.railSlot}>
        <Rail currentPrefix={prefix} />
      </div>
      <header className={styles.topbar}>
        <ProjectMenu currentPrefix={prefix} />
        <OfflineBadge />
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
          <OfflineBadge />
        </div>
        <Outlet />
      </main>
      <ToastHost />
      <TokenPrompt />
    </div>
  );
}
