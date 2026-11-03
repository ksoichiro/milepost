import { useEffect, useRef } from "react";
import { marqueeDuration, marqueeKeyframes } from "../lib/marquee";
import styles from "./TitleMarquee.module.css";

// `className` sizes the overlay to the box it covers (padding, font).
type Props = { text: string; shift: number; className?: string };

// Drawn over the title field, which hides its own text meanwhile. It lets
// clicks through to the field and is hidden from assistive technology,
// which reads the field instead.
export function TitleMarquee({ text, shift, className }: Props) {
  const inner = useRef<HTMLSpanElement>(null);

  useEffect(() => {
    const element = inner.current;
    if (element === null || typeof element.animate !== "function") return;
    const animation = element.animate(marqueeKeyframes(shift), {
      duration: marqueeDuration(shift),
      iterations: Infinity,
    });
    return () => animation.cancel();
  }, [shift]);

  return (
    <div
      className={className === undefined ? styles.marquee : `${styles.marquee} ${className}`}
      aria-hidden="true"
      data-marquee=""
    >
      <span ref={inner} className={styles.marqueeText}>
        {text}
      </span>
    </div>
  );
}
