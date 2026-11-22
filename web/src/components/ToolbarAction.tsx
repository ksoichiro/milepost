import * as Tooltip from "@radix-ui/react-tooltip";
import { useEffect, useRef, useState, type ReactNode } from "react";
import styles from "./ToolbarAction.module.css";

export function ToolbarAction({ label, children }: { label: string; children: ReactNode }) {
  const [open, setOpen] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const longPress = useRef(false);
  const start = useRef({ x: 0, y: 0 });
  const clear = () => clearTimeout(timer.current);
  useEffect(() => () => clearTimeout(timer.current), []);
  return (
    <Tooltip.Provider delayDuration={300}>
      <Tooltip.Root open={open} onOpenChange={setOpen}>
        <Tooltip.Trigger asChild>
          <span
            className={styles.trigger}
            data-testid="toolbar-action"
            onPointerDownCapture={(event) => {
              if (event.pointerType !== "touch") return;
              longPress.current = false;
              start.current = { x: event.clientX, y: event.clientY };
              timer.current = setTimeout(() => {
                longPress.current = true;
                setOpen(true);
              }, 500);
            }}
            onPointerUpCapture={() => {
              clear();
              if (longPress.current) setOpen(false);
            }}
            onPointerCancelCapture={() => {
              clear();
              setOpen(false);
            }}
            onPointerMoveCapture={(event) => {
              if (
                event.pointerType === "touch" &&
                !longPress.current &&
                Math.hypot(event.clientX - start.current.x, event.clientY - start.current.y) > 10
              )
                clear();
            }}
            onClickCapture={(event) => {
              if (longPress.current) {
                event.preventDefault();
                event.stopPropagation();
                longPress.current = false;
              }
            }}
            onContextMenu={(event) => {
              if (longPress.current) event.preventDefault();
            }}
          >
            {children}
          </span>
        </Tooltip.Trigger>
        <Tooltip.Portal>
          <Tooltip.Content className={styles.tooltip} sideOffset={4}>
            {label}
          </Tooltip.Content>
        </Tooltip.Portal>
      </Tooltip.Root>
    </Tooltip.Provider>
  );
}
