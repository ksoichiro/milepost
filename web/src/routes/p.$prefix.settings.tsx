import { createFileRoute } from "@tanstack/react-router";

export const Route = createFileRoute("/p/$prefix/settings")({
  component: SettingsPage,
});

function SettingsPage() {
  const { prefix } = Route.useParams();
  return (
    <section>
      <h1>Settings</h1>
      <p>project {prefix}</p>
    </section>
  );
}
