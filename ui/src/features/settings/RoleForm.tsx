import { AutoGrowTextarea } from "../../components/ui";
import { useId } from "react";
import { useForm } from "react-hook-form";
import { zodResolver } from "@hookform/resolvers/zod";
import { z } from "zod";
import { slugSchema, type RoleResponse } from "../../schemas/role";

const schema = z.object({
  role: slugSchema.optional(),
  title: z.string().min(1, "title is required").max(120),
  system_prompt: z.string(),
  skip_permissions: z.enum(["null", "true", "false"]),
  chuck_aware: z.boolean(),
});

type FormValues = z.infer<typeof schema>;

function skipPermissionsToValue(v: boolean | null | undefined): "null" | "true" | "false" {
  if (v === true) return "true";
  if (v === false) return "false";
  return "null";
}

function skipPermissionsFromValue(v: "null" | "true" | "false"): boolean | null {
  if (v === "true") return true;
  if (v === "false") return false;
  return null;
}

interface RoleFormProps {
  /** Initial values for edit mode. When present, the role id field is hidden. */
  initial?: RoleResponse;
  onSubmit: (data: RoleResponse) => void;
  onCancel: () => void;
  submitting?: boolean;
  error?: string;
}

export function RoleForm({ initial, onSubmit, onCancel, submitting, error }: RoleFormProps) {
  const isEdit = !!initial;
  const fieldId = useId();
  const awarenessHelpID = useId();
  const {
    register,
    handleSubmit,
    formState: { errors },
  } = useForm<FormValues>({
    resolver: zodResolver(schema),
    defaultValues: {
      role: initial?.role,
      title: initial?.title ?? "",
      system_prompt: initial?.system_prompt ?? "",
      skip_permissions: skipPermissionsToValue(initial?.skip_permissions),
      chuck_aware: initial?.chuck_aware !== false,
    },
  });

  const submit = (vals: FormValues) => {
    onSubmit({
      role: isEdit ? initial!.role : vals.role!,
      title: vals.title,
      system_prompt: vals.system_prompt,
      skip_permissions: skipPermissionsFromValue(vals.skip_permissions),
      chuck_aware: vals.chuck_aware,
    });
  };

  return (
    <form onSubmit={handleSubmit(submit)} className="config-form" data-slot="form">
      {!isEdit && (
        <div className="form-field">
          <label htmlFor={`${fieldId}-role`}>Role ID (slug)</label>
          <input id={`${fieldId}-role`} {...register("role")} placeholder="e.g. security-reviewer" />
          {errors.role && <span className="form-error">{errors.role.message}</span>}
        </div>
      )}
      {isEdit && (
        <div className="form-field">
          <label htmlFor={`${fieldId}-role`}>Role ID</label>
          <input id={`${fieldId}-role`} value={initial.role} disabled className="form-input-disabled" />
          <span className="form-hint">Role ID cannot be changed after creation</span>
        </div>
      )}
      <div className="form-field">
        <label htmlFor={`${fieldId}-title`}>Title</label>
        <input id={`${fieldId}-title`} {...register("title")} placeholder="e.g. Security Reviewer" />
        {errors.title && <span className="form-error">{errors.title.message}</span>}
      </div>
      <div className="form-field">
        <label htmlFor={`${fieldId}-prompt`}>System prompt</label>
        <AutoGrowTextarea id={`${fieldId}-prompt`} {...register("system_prompt")} rows={5} placeholder="Optional system prompt..." />
      </div>
      <div className="form-field">
        <label>
          <input type="checkbox" aria-describedby={awarenessHelpID} {...register("chuck_aware")} /> Chuck aware agent
        </label>
        <span id={awarenessHelpID} className="form-hint">Adds Chuck operating guidance to the agent's system instructions.</span>
      </div>
      <div className="form-field">
        <label htmlFor={`${fieldId}-permissions`}>Skip permissions</label>
        <select id={`${fieldId}-permissions`} {...register("skip_permissions")}>
          <option value="null">Use default permissions</option>
          <option value="true">Always skip</option>
          <option value="false">Always prompt</option>
        </select>
      </div>
      {isEdit && (
        <p className="form-hint">Editing a role affects future launches only.</p>
      )}
      {error && <p className="form-error">{error}</p>}
      <div className="form-actions">
        <button type="button" onClick={onCancel} disabled={submitting}>
          Cancel
        </button>
        <button type="submit" className="ad-button-primary" disabled={submitting}>
          {submitting ? "Saving…" : isEdit ? "Update" : "Create"}
        </button>
      </div>
    </form>
  );
}
