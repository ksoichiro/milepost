import { createFileRoute } from "@tanstack/react-router";
import { SettingsScreen } from "../features/settings/SettingsScreen";

export const Route = createFileRoute("/p/$prefix/settings")({
  component: SettingsPage,
});

function SettingsPage() {
  const { prefix } = Route.useParams();
  return <SettingsScreen prefix={prefix} />;
}
