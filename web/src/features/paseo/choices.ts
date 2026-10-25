import type { PaseoProvider } from "../../api/types";

export type PaseoChoices = { provider: string; model: string; thinking: string };

type Saved = { provider: string | null; model: string | null; thinking: string | null };

// The remembered choice wins while Paseo still offers it. Each level falls
// back on its own, so a model that was removed keeps the provider.
export function pickChoices(providers: PaseoProvider[], saved: Saved): PaseoChoices {
  const provider = providers.find((p) => p.id === saved.provider) ?? providers[0];
  if (provider === undefined) return { provider: "", model: "", thinking: "" };
  const models = provider.models ?? [];
  const model = models.find((m) => m.id === saved.model) ?? models[0];
  if (model === undefined) return { provider: provider.id, model: "", thinking: "" };
  const options = model.thinking ?? [];
  // The select shows what is sent, so a default that is not in the list
  // (or empty) falls back to the first option.
  const thinking =
    saved.thinking !== null && options.includes(saved.thinking)
      ? saved.thinking
      : options.includes(model.default_thinking)
        ? model.default_thinking
        : (options[0] ?? "");
  return { provider: provider.id, model: model.id, thinking };
}
