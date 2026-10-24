import { toast } from "../components/Toast";

// Resolves false instead of throwing: the clipboard is refused on insecure
// origins and without a user gesture, and the toast already tells the user.
export async function copyText(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text);
  } catch {
    toast.error("Could not copy to the clipboard.");
    return false;
  }
  toast.info("Copied");
  return true;
}
