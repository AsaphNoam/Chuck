import { useState } from "react";
import * as Dialog from "@radix-ui/react-dialog";
import { useRoles, useCreateRole, useUpdateRole, useDeleteRole, useConfig, usePutConfig, configErrorMessage } from "../../api/config";
import { useUiStore } from "../../store/uiStore";
import type { RoleResponse } from "../../schemas/role";
import { ConfirmDialog } from "../../components/ui";
import { useDialogFocusReturn } from "../../components/ui/useDialogFocusReturn";
import { RoleForm } from "./RoleForm";
import { SettingsHeader } from "./SettingsHeader";
import { SettingsReadError } from "./SettingsReadError";
import { isCanonicalNoPersona } from "../../lib/personas";

type DeleteDialog = { id: string; force?: boolean; agents?: string[]; error?: string };

export function RolesEditor() {
  const { data: roles, isLoading, error: readError, isError, isFetching, refetch } = useRoles();
  const createRole = useCreateRole();
  const updateRole = useUpdateRole();
  const deleteRole = useDeleteRole();
  const config = useConfig();
  const putConfig = usePutConfig();
  const pushError = useUiStore((state) => state.pushError);

  const [open, setOpen] = useState(false);
  const dialogFocus = useDialogFocusReturn(open);
  const [editing, setEditing] = useState<RoleResponse | null>(null);
  const [formError, setFormError] = useState("");
  const [deleting, setDeleting] = useState<DeleteDialog | null>(null);
  const [defaultError, setDefaultError] = useState("");

  function setDefaultPersona(id: string, checked: boolean) {
    setDefaultError("");
    putConfig.mutate({ default_role: checked ? id : "default" }, {
      onError: (error) => setDefaultError(`Default persona was not saved: ${configErrorMessage(error)}`),
    });
  }

  function openCreate() {
    setEditing(null);
    setFormError("");
    setOpen(true);
  }

  function openEdit(id: string, role: Omit<RoleResponse, "role">) {
    setEditing({ role: id, ...role });
    setFormError("");
    setOpen(true);
  }

  function handleSubmit(data: RoleResponse) {
    setFormError("");
    if (editing) {
      const { role, ...fields } = data;
      void role;
      updateRole.mutate(
        { id: editing.role, data: fields },
        {
          onSuccess: () => setOpen(false),
          onError: (e) => setFormError(configErrorMessage(e)),
        },
      );
    } else {
      createRole.mutate(data, {
        onSuccess: () => setOpen(false),
        onError: (e) => setFormError(configErrorMessage(e)),
      });
    }
  }

  function confirmDelete() {
    if (!deleting) return;
    deleteRole.mutate(
      { id: deleting.id, force: deleting.force },
      {
        onSuccess: () => setDeleting(null),
        onError: (err) => {
          const e = err as { status?: number; body?: { agents?: string[] } };
          if (e?.status === 409 && !deleting.force) {
            const agents = e?.body?.agents ?? [];
            setDeleting({ id: deleting.id, force: true, agents });
            return;
          }
          const message = configErrorMessage(err);
          setDeleting((current) => current ? { ...current, error: message } : current);
          pushError("Delete role failed", message);
        },
      },
    );
  }

  if (isLoading) return <p data-ui="config-editor" data-state="loading" data-variant="roles">Loading roles…</p>;
  if (isError && !roles) return <SettingsReadError section="roles" error={readError} retry={() => void refetch()} retrying={isFetching} />;

  const entries = Object.entries(roles ?? {}).filter(([id, role]) => !isCanonicalNoPersona(id, role));
  const hasNoPersona = isCanonicalNoPersona("default", roles?.default);

  return (
    <div className="config-editor" data-ui="config-editor" data-state={formError ? "error" : entries.length === 0 ? "empty" : undefined} data-variant="roles">
      <SettingsHeader eyebrow="Roles" title="Roles">
        <button className="ad-button-primary" onClick={openCreate}>New role</button>
      </SettingsHeader>

      <p className="form-hint">Choose a default for new agents. When none is checked, new agents use No persona.</p>
      {!hasNoPersona && <p className="form-hint">Restore the empty Default role to enable No persona before clearing the selected default.</p>}
      {config.isError && <p className="form-error" role="alert">Default persona could not be loaded: {configErrorMessage(config.error)}</p>}
      {defaultError && <p className="form-error" role="alert">{defaultError}</p>}
      {putConfig.isPending && <p role="status">Saving default persona…</p>}

      {entries.length === 0 && (
        <p className="config-empty">No roles defined. Create one to get started.</p>
      )}
      <ul className="config-list" data-slot="list">
        {entries.map(([id, role]) => (
          <li key={id} className="config-list-item config-row-grid" data-slot="item">
            <div className="config-row-identity">
              <strong>{role.title}</strong>
              <code className="config-slug">{id}</code>
            </div>
            <div className="config-row-detail">
              <span className={role.skip_permissions == null ? "config-badge config-badge-neutral" : "config-badge"}>
                {role.skip_permissions == null ? "Default permissions" : role.skip_permissions ? "Always skip" : "Always prompt"}
              </span>
              {role.system_prompt && (
                <p className="config-excerpt">{role.system_prompt.slice(0, 80)}</p>
              )}
            </div>
            <div className="config-list-item-actions" data-slot="actions">
              <label className="toggle-row">
                <input
                  type="checkbox"
                  aria-label={`Use ${role.title} as default persona`}
                  checked={config.data?.default_role === id}
                  disabled={!config.data || config.isError || putConfig.isPending || (config.data.default_role === id && !hasNoPersona)}
                  onChange={(event) => setDefaultPersona(id, event.target.checked)}
                />
                Default persona
              </label>
              <button className="ad-button-secondary" onClick={() => openEdit(id, role)}>Edit</button>
              <button onClick={() => setDeleting({ id })} className="config-text-action-danger ad-button-danger">
                Delete
              </button>
            </div>
          </li>
        ))}
      </ul>

      <Dialog.Root open={open} onOpenChange={setOpen}>
        <Dialog.Portal>
          <Dialog.Overlay className="dialog-overlay" data-ui="dialog" data-slot="overlay" />
          <Dialog.Content {...dialogFocus} className="dialog-content" data-ui="dialog" data-slot="content" data-variant="default">
            <Dialog.Title>{editing ? "Edit role" : "New role"}</Dialog.Title>
            <RoleForm
              initial={editing ?? undefined}
              onSubmit={handleSubmit}
              onCancel={() => setOpen(false)}
              submitting={createRole.isPending || updateRole.isPending}
              error={formError}
            />
          </Dialog.Content>
        </Dialog.Portal>
      </Dialog.Root>
      {deleting && (
        <ConfirmDialog
          open
          title={deleting.force ? `Delete role "${deleting.id}" anyway?` : `Delete role "${deleting.id}"?`}
          confirmLabel={deleting.force ? "Delete anyway" : "Delete role"}
          destructive
          pending={deleteRole.isPending}
          onCancel={() => setDeleting(null)}
          onConfirm={confirmDelete}
        >
          {deleting.force ? (
            <>
              <p>Running agents keep their already-composed role configuration.</p>
              {deleting.agents && deleting.agents.length > 0 && <p>In use by: {deleting.agents.join(", ")}</p>}
            </>
          ) : <p>This removes the role definition.</p>}
          {deleting.error && <p className="form-error">{deleting.error}</p>}
        </ConfirmDialog>
      )}
    </div>
  );
}
