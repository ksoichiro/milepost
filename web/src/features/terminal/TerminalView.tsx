import { FitAddon } from "@xterm/addon-fit";
import { Terminal as XTerm } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { useEffect, useRef, useState } from "react";
import { ApiError } from "../../api/client";
import type { Terminal } from "../../api/types";
import { usePreferences } from "../../lib/preferences";
import { InputQueue, sendInput } from "./input";
import { arrowKey, withCtrl, type ArrowKey } from "./keys";
import { followTerminal } from "./stream";
import styles from "./TerminalPanel.module.css";
import { scrollByTouch } from "./touch";

// The colors of the page as the terminal understands them. A custom property
// holds whatever was written there, so an element has to resolve it.
function pageTheme(host: HTMLElement) {
  const probe = document.createElement("span");
  host.append(probe);
  const resolve = (name: string) => {
    probe.style.color = `var(${name})`;
    return getComputedStyle(probe).color;
  };
  const theme = {
    background: resolve("--bg"),
    foreground: resolve("--fg"),
    cursor: resolve("--accent"),
    cursorAccent: resolve("--bg"),
    selectionBackground: resolve("--fg-faint"),
  };
  probe.remove();
  return theme;
}

const arrowKeys: { key: ArrowKey; label: string; text: string }[] = [
  { key: "left", label: "Left", text: "←" },
  { key: "up", label: "Up", text: "↑" },
  { key: "down", label: "Down", text: "↓" },
  { key: "right", label: "Right", text: "→" },
];

// The screen of one terminal. Mounted again for another terminal (key), and
// filled from what the server still has.
export function TerminalView({
  id,
  fresh,
  keyRow,
  onTerminal,
}: {
  id: string;
  // This browser has just opened it, so nobody has answered what its programs
  // asked the terminal.
  fresh: boolean;
  keyRow: boolean;
  onTerminal(terminal: Terminal): void;
}) {
  const host = useRef<HTMLDivElement>(null);
  const term = useRef<XTerm | null>(null);
  const write = useRef<(data: string) => void>(() => {});
  const [connected, setConnected] = useState<boolean | undefined>(undefined);
  const [ended, setEnded] = useState(false);
  const [problem, setProblem] = useState<string | undefined>(undefined);
  const [ctrl, setCtrl] = useState(false);
  const ctrlRef = useRef(false);
  const latest = useRef({ fresh, onTerminal });
  useEffect(() => {
    latest.current = { fresh, onTerminal };
  });
  const { theme, palette, importedPalettes, token } = usePreferences();

  function holdCtrl(next: boolean) {
    ctrlRef.current = next;
    setCtrl(next);
  }

  useEffect(() => {
    const element = host.current;
    if (element === null) return;
    const controller = new AbortController();
    let online = false;
    let first = true;
    // Writes of old output that the screen has not worked off yet.
    let replaying = 0;
    const screen = new XTerm({
      cursorBlink: true,
      fontFamily: getComputedStyle(element).fontFamily,
      fontSize: 13,
      // The 16 colors are made for a dark screen.
      minimumContrastRatio: 4.5,
      scrollback: 5000,
      theme: pageTheme(element),
    });
    const fit = new FitAddon();
    screen.loadAddon(fit);
    screen.open(element);
    fit.fit();
    term.current = screen;

    const queue = new InputQueue(
      (body) => sendInput(id, body),
      (error) => {
        // Its end comes with the stream.
        if (error instanceof ApiError && error.status === 409) return;
        setProblem(
          `What you typed was not sent: ${
            error instanceof ApiError ? error.detail : "the server does not answer"
          }`,
        );
      },
    );
    const encoder = new TextEncoder();
    write.current = (data) => {
      if (online) queue.type(encoder.encode(data));
    };
    screen.onData((data) => {
      if (replaying > 0) return;
      const held = ctrlRef.current;
      if (held) {
        ctrlRef.current = false;
        setCtrl(false);
      }
      setProblem(undefined);
      write.current(held ? withCtrl(data) : data);
    });
    screen.onBinary((data) => {
      if (online && replaying === 0) {
        queue.type(Uint8Array.from(data, (char) => char.charCodeAt(0)));
      }
    });
    screen.onResize(({ cols, rows }) => {
      if (online) queue.resize(cols, rows);
    });
    const observer = new ResizeObserver(() => fit.fit());
    observer.observe(element);
    const stopTouch = scrollByTouch(element, screen);

    void followTerminal(
      id,
      {
        output(data, old) {
          // A program's question to the terminal (its colors, say) that is
          // drawn again must not be answered again: the answer would end up
          // in the shell as if it was typed.
          if (old && !(first && latest.current.fresh)) {
            replaying += 1;
            screen.write(data, () => (replaying -= 1));
          } else screen.write(data);
        },
        reset: () => screen.reset(),
        terminal(terminal) {
          setEnded(terminal.state === "ended");
          latest.current.onTerminal(terminal);
        },
        connected(next) {
          if (!next) first = false;
          online = next;
          setConnected(next);
          // The shell has the size of the browser that came last.
          if (next) queue.resize(screen.cols, screen.rows);
        },
        failed: setProblem,
      },
      controller.signal,
    );
    screen.focus();
    return () => {
      controller.abort();
      observer.disconnect();
      stopTouch();
      screen.dispose();
      term.current = null;
    };
    // A new token connects again after the old one was refused.
  }, [id, token]);

  useEffect(() => {
    if (host.current !== null && term.current !== null) {
      term.current.options.theme = pageTheme(host.current);
    }
  }, [theme, palette, importedPalettes]);

  function press(data: string) {
    setProblem(undefined);
    write.current(data);
    term.current?.focus();
  }

  const notice =
    problem ??
    (connected === false && !ended ? "Reconnecting. What you type now is not sent." : undefined);

  return (
    <>
      {notice !== undefined && (
        <p role="status" className={styles.notice}>
          {notice}
        </p>
      )}
      <div ref={host} className={styles.screen} data-testid="terminal-screen" />
      {keyRow && !ended && (
        // The press must not take the focus, which would close the keyboard.
        <div
          className={styles.keys}
          role="toolbar"
          aria-label="Terminal keys"
          onPointerDown={(event) => event.preventDefault()}
          onMouseDown={(event) => event.preventDefault()}
        >
          <button type="button" onClick={() => press("\x1b")}>
            Esc
          </button>
          <button type="button" onClick={() => press("\t")}>
            Tab
          </button>
          <button
            type="button"
            aria-pressed={ctrl}
            onClick={() => {
              holdCtrl(!ctrl);
              term.current?.focus();
            }}
          >
            Ctrl
          </button>
          {arrowKeys.map(({ key, label, text }) => (
            <button
              key={key}
              type="button"
              aria-label={label}
              onClick={() => {
                const application = term.current?.modes.applicationCursorKeysMode ?? false;
                press(arrowKey(key, application, ctrl));
                holdCtrl(false);
              }}
            >
              {text}
            </button>
          ))}
          <button type="button" aria-label="Ctrl-C" onClick={() => press("\x03")}>
            ^C
          </button>
        </div>
      )}
    </>
  );
}
