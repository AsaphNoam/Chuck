import { Link } from "react-router-dom";
import { useAgentThinkTanks } from "../../api/thinkTanks";
import { agentConversationPath } from "../../lib/agentConversation";
import { useProjects } from "../../api/config";
import { projectTitle as projectTitleOf } from "../../lib/labels";
import type { ThinkTankSummary } from "../../schemas/thinkTank";
import { judgeText, phaseLabel, roomTitle, summaryStatus, thinkTankPath } from "./roomText";

/** RoomCue is the compact Think Tank identification under an agent's
 *  ordinary header: the room title and whether this agent is taking a room
 *  turn now. Full goal, membership and the Send/Steer explanation live in the
 *  Think Tank tab (FS-03.R69, R71, FS-21.R45). It renders nothing for an
 *  agent in no room. */
export function RoomCue({ agentId }: { agentId: string }) {
  const rooms = useAgentThinkTanks(agentId);
  const list = rooms.data?.rooms ?? [];
  if (list.length === 0) return null;
  const turnIn = list.find((room) => room.active_attempts.some((a) => a.agent_id === agentId));
  const shown = turnIn ?? list.find((room) => room.phase !== "ended") ?? list[0];
  const more = list.length - 1;
  return (
    <p className="room-turn-notice" data-ui="think-tank" data-slot="turn-notice" data-state={turnIn ? "active" : "settled"} role="status">
      <span>Think Tank</span>
      <Link to={thinkTankPath(shown.room_id)}>{roomTitle(shown)}</Link>
      <span>{turnIn ? "Taking a room turn — Steer shapes it privately; Send waits for it to end" : phaseLabel(shown.phase)}</span>
      {more > 0 && <span>+{more} more in the Think Tank tab</span>}
    </p>
  );
}

/** ThinkTankTab summarizes each room and links to its room and member conversations. */
export function ThinkTankTab({ agentId }: { agentId: string }) {
  const rooms = useAgentThinkTanks(agentId);
  if (rooms.isError) return <p className="form-error">Could not load this agent's Think Tanks.</p>;
  if (rooms.isLoading) return <p>Loading Think Tanks…</p>;
  const list = rooms.data?.rooms ?? [];
  if (list.length === 0) return <p>This agent is not in a Think Tank.</p>;
  return (
    <div className="think-tank-tab" data-ui="think-tank" data-slot="membership">
      {list.map((room) => <Membership key={room.room_id} room={room} agentId={agentId} />)}
      {rooms.data?.clipped && <p role="status">Showing the {list.length} most recent Think Tanks; older ones are not listed here.</p>}
    </div>
  );
}

function Membership({ room, agentId }: { room: ThinkTankSummary; agentId: string }) {
  const projects = useProjects();
  const linked = room.roster.filter((member) => member.agent_id !== agentId);
  const duplicateNames = new Set(linked.filter((member, index) => linked.some((other, otherIndex) => otherIndex !== index && other.name === member.name)).map((member) => member.name));
  const projectLabel = (project: string) => projectTitleOf(projects.data, project);
  const labels = linked.map((member) => duplicateNames.has(member.name)
    ? member.name + " · " + projectLabel(member.project)
    : member.name);
  const labelsByText = new Map<string, number[]>();
  labels.forEach((label, index) => labelsByText.set(label, [...(labelsByText.get(label) ?? []), index]));
  for (const indexes of labelsByText.values()) {
    if (indexes.length > 1) {
      for (const index of indexes) labels[index] += " #" + (indexes.indexOf(index) + 1);
    }
  }
  const active = new Set(room.active_attempts.map((attempt) => attempt.agent_id));
  const status = summaryStatus(room);
  const detail = room.judge_status === "failed" && !room.hold
    ? judgeText(room.judge_status)
    : room.control === "pause_requested" && room.phase !== "ended" && !room.hold
      ? "Pausing after the current turn."
      : status.text;
  return (
    <section className="think-tank-membership" aria-label={roomTitle(room)}>
      <nav className="think-tank-membership-nav" aria-label={roomTitle(room) + " navigation"}>
        <Link className="think-tank-room-link" to={thinkTankPath(room.room_id)}>{roomTitle(room)}</Link>
        <span className="think-tank-membership-status">{detail}</span>
        <span className="think-tank-membership-ceiling" aria-label="Remaining participant turns">
          {room.phase === "ended" ? "—" : `${room.total_remaining} turns remaining`}
        </span>
        <div className="think-tank-member-links">
          {linked.map((member, index) => {
            const isActive = active.has(member.agent_id);
            const label = labels[index];
            if (!member.exists) return <span className="think-tank-member-unavailable" key={member.agent_id}>{label + " (unavailable)"}</span>;
            return (
              <Link
                className={"ad-button ad-button-secondary think-tank-member-link" + (isActive ? " is-active" : "")}
                data-state={isActive ? "active" : "settled"}
                data-label={label}
                key={member.agent_id}
                to={agentConversationPath(member.agent_id)}
                aria-label={isActive ? label + ", taking a room turn" : label}
              >
                <span>{label}</span>
              </Link>
            );
          })}
        </div>
      </nav>
    </section>
  );
}
