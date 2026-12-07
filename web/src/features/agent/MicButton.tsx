import { Mic } from "lucide-react";
import { ButtonIcon } from "../../components/ButtonIcon";
import styles from "./Attachments.module.css";
import type { SpeechInput } from "./useSpeechInput";

// The dictation button. It is absent where the browser has no speech recognition.
export function MicButton({
  speech,
  className,
  disabled,
}: {
  speech: SpeechInput;
  className?: string;
  disabled?: boolean;
}) {
  if (!speech.supported) return null;
  return (
    <button
      type="button"
      className={className}
      aria-label="Dictate"
      title={speech.listening ? "Stop dictation" : "Dictate with your voice"}
      aria-pressed={speech.listening}
      data-listening={speech.listening ? "true" : undefined}
      disabled={disabled}
      onClick={speech.toggle}
    >
      <ButtonIcon icon={Mic} />
      {speech.listening ? "Listening…" : "Dictate"}
    </button>
  );
}

// Why dictation failed, in the place of the attachment errors.
export function SpeechError({ speech }: { speech: SpeechInput }) {
  if (speech.error === null) return null;
  return (
    <p className={styles.error} role="alert">
      {speech.error}
    </p>
  );
}
