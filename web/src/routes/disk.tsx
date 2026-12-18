import { createFileRoute } from "@tanstack/react-router";
import { DiskScreen } from "../features/disk/DiskScreen";

export const Route = createFileRoute("/disk")({
  component: DiskScreen,
});
