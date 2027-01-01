import { useLookups, useProjects } from "../../api/queries";
import { Skeleton } from "../../components/Skeleton";
import { ProjectSection } from "./ProjectSection";
import { RunnersSection } from "./RunnersSection";
import styles from "./SettingsScreen.module.css";
import { StatusesSection } from "./StatusesSection";
import { TypesSection } from "./TypesSection";

export function SettingsScreen({ prefix }: { prefix: string }) {
  const projects = useProjects();
  const lookups = useLookups(prefix);
  const project = projects.data?.find(
    (candidate) => candidate.prefix.toUpperCase() === prefix.toUpperCase(),
  );

  return (
    <div className={styles.screen}>
      <h1 className={styles.heading}>Settings</h1>
      {project === undefined || lookups.statuses === undefined || lookups.types === undefined ? (
        projects.isError || lookups.error !== null ? (
          <p role="alert">Could not load settings.</p>
        ) : (
          <Skeleton rows={4} />
        )
      ) : (
        <>
          <ProjectSection key={project.prefix} project={project} />
          <RunnersSection key={`${project.prefix}-runners`} project={project} />
          <StatusesSection prefix={project.prefix} statuses={lookups.statuses} />
          <TypesSection prefix={project.prefix} types={lookups.types} />
        </>
      )}
    </div>
  );
}
