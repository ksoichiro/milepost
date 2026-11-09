import { useRefineStatus, useSettings } from "../api/queries";

// What a Launch template falls back to, and the language {language} stands
// for, as the server resolves them for automatic starts: the project's own
// value, then the server-wide one, then the built-in text from the settings
// API. Fields are undefined until those requests have answered.
export function useLaunchDefaults(project: {
  launch_template?: string;
  refine_language?: string | null;
}) {
  const settings = useSettings().data;
  const refine = useRefineStatus().data;
  // What an empty project template resolves to.
  const inherited = settings
    ? settings.launch_template || settings.launch_template_default
    : undefined;
  const language = project.refine_language || refine?.default_language;
  return {
    inherited,
    // What an empty server-wide template resolves to.
    builtIn: settings?.launch_template_default,
    template: project.launch_template || inherited,
    language,
  };
}
