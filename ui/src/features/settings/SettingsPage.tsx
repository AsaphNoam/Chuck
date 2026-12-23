import * as Tabs from "@radix-ui/react-tabs";
import { useState } from "react";
import { useSearchParams } from "react-router-dom";
import { RolesEditor } from "./RolesEditor";
import { ProjectsEditor } from "./ProjectsEditor";
import { BackendsEditor } from "./BackendsEditor";
import { NotificationsEditor } from "./NotificationsEditor";
import { AppearanceEditor } from "./AppearanceEditor";
import { TaskConcurrencyEditor } from "./TaskConcurrencyEditor";
import { RemoteEditor } from "./RemoteEditor";
import { QuotaContinuationEditor } from "./QuotaContinuationEditor";
import { PermissionPolicyEditor } from "./PermissionPolicyEditor";

export function SettingsPage() {
  const [searchParams, setSearchParams] = useSearchParams();
  const tabValues = ["roles", "projects", "backends", "notifications", "appearance", "tasks", "remote"] as const;
  const requestedTab = searchParams.get("tab");
  const tab = tabValues.find((value) => value === requestedTab) ?? "roles";
  const [visited, setVisited] = useState(() => new Set([tab]));
  if (!visited.has(tab)) setVisited(new Set([...visited, tab]));
  return (
    <div className="settings-page" data-ui="settings">
      <h1 data-slot="header">Settings</h1>
      <Tabs.Root value={tab} onValueChange={(value) => {
        const next = new URLSearchParams(searchParams);
        next.set("tab", value);
        setSearchParams(next, { replace: true });
      }} className="settings-tabs">
        <Tabs.List className="settings-tabs-list" data-slot="navigation">
          <Tabs.Trigger value="roles">Roles</Tabs.Trigger>
          <Tabs.Trigger value="projects">Projects</Tabs.Trigger>
          <Tabs.Trigger value="backends">Backends</Tabs.Trigger>
          <Tabs.Trigger value="notifications">Notifications</Tabs.Trigger>
          <Tabs.Trigger value="appearance">Appearance</Tabs.Trigger>
          <Tabs.Trigger value="tasks">Tasks</Tabs.Trigger>
          <Tabs.Trigger value="remote">Remote</Tabs.Trigger>
        </Tabs.List>
        <Tabs.Content value="roles" forceMount={visited.has("roles") || undefined} hidden={tab !== "roles"} className="settings-tab-content" data-slot="content">
          <PermissionPolicyEditor />
          <RolesEditor />
        </Tabs.Content>
        <Tabs.Content value="projects" forceMount={visited.has("projects") || undefined} hidden={tab !== "projects"} className="settings-tab-content" data-slot="content">
          <ProjectsEditor />
        </Tabs.Content>
        <Tabs.Content value="backends" forceMount={visited.has("backends") || undefined} hidden={tab !== "backends"} className="settings-tab-content" data-slot="content">
          <BackendsEditor requestedBackendId={searchParams.get("backend") ?? undefined} />
        </Tabs.Content>
        <Tabs.Content value="notifications" forceMount={visited.has("notifications") || undefined} hidden={tab !== "notifications"} className="settings-tab-content" data-slot="content">
          <NotificationsEditor />
        </Tabs.Content>
        <Tabs.Content value="appearance" forceMount={visited.has("appearance") || undefined} hidden={tab !== "appearance"} className="settings-tab-content" data-slot="content">
          <AppearanceEditor />
        </Tabs.Content>
        <Tabs.Content value="tasks" forceMount={visited.has("tasks") || undefined} hidden={tab !== "tasks"} className="settings-tab-content" data-slot="content">
          <TaskConcurrencyEditor />
          <QuotaContinuationEditor />
        </Tabs.Content>
        <Tabs.Content value="remote" forceMount={visited.has("remote") || undefined} hidden={tab !== "remote"} className="settings-tab-content" data-slot="content">
          <RemoteEditor />
        </Tabs.Content>
      </Tabs.Root>
    </div>
  );
}
