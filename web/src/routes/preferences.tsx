import { createFileRoute } from "@tanstack/react-router";

export const Route = createFileRoute("/preferences")({
  component: PreferencesPage,
});

function PreferencesPage() {
  return (
    <section>
      <h1>Preferences</h1>
    </section>
  );
}
