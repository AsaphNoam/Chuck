import { useState } from "react";
import { useFollowUpCollections, type FollowUpCollectionSummary } from "../../api/followUps";
import { ProjectFollowUpsDialog } from "./ProjectFollowUpsDialog";

// FS-23.R6 / TS-16.R4 (FOLLOWUP-DESIGN-3): follow-ups outlive their project
// definition. Collections that no longer belong to an active definition are
// listed here, distinguished by title, creation date and id, and open by id;
// a recreated project with the same slug never inherits them.
export function RetainedFollowUps() {
  const collections = useFollowUpCollections();
  const [open, setOpen] = useState<FollowUpCollectionSummary | null>(null);
  const retained = (collections.data?.collections ?? []).filter((c) => !c.active && c.item_total > 0);
  if (collections.isError || retained.length === 0) return null;
  return (
    <section className="archive-follow-ups" data-ui="follow-ups" data-slot="retained" aria-labelledby="retained-follow-ups-title">
      <h2 id="retained-follow-ups-title">Retained follow-ups</h2>
      <p className="archive-search-scope">From projects that were removed or replaced. A recreated project starts its own list.</p>
      <ul className="archive-follow-ups-list">
        {retained.map((c) => (
          <li key={c.collection_id}>
            <button type="button" className="ad-button-ghost" onClick={() => setOpen(c)}>
              <strong>{c.title || c.project}</strong>
              <span> · {c.project} · created {new Date(c.created_at).toLocaleDateString()} · {c.open_total} open of {c.item_total}</span>
              <code className="archive-follow-ups-id">{c.collection_id}</code>
            </button>
          </li>
        ))}
      </ul>
      {open && (
        <ProjectFollowUpsDialog projectId={open.project} collectionId={open.collection_id}
          title={`${open.title || open.project} (retained ${new Date(open.created_at).toLocaleDateString()})`}
          onClose={() => setOpen(null)} />
      )}
    </section>
  );
}
