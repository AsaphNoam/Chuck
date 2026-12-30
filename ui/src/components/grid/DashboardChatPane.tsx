import { useEffect, useRef, useState } from "react";
import { useNavigate } from "react-router-dom";
import { useProjects } from "../../api/config";
import { sseClient } from "../../api/sse";
import type { AgentState } from "../../api/types";
import { useTranscriptStore } from "../../store/transcriptStore";
import { Composer } from "../chat/Composer";
import { TranscriptView } from "../chat/TranscriptView";
import { useHeldProjection } from "../chat/useHeldProjection";
import { RevealInFinderProvider } from "../../lib/revealInFinder";
import type { FileLink } from "../chat/renderers/filePath";
import { CONVERSATION_FILE_KEYS, writeFileTarget } from "../../features/fileTabs/useFileTabRoute";
import { SideChatControls } from "../../features/sideChat/SideChatControls";
import { sideChatDesktopPath } from "../../features/sideChat/SideChatPicker";
import { useUiStore } from "../../store/uiStore";
import { resumeAgent } from "../../api/client";
import { agentStatus } from "../../lib/agentStatus";
import { useMarkReplyOpened } from "../../lib/useMarkReplyOpened";

export function DashboardChatPane({ agent, sideChatParent }: { agent: AgentState; sideChatParent?: AgentState }) {
  const events = useTranscriptStore((state) => state.byAgent[agent.agent_id] ?? []);
  const navigate = useNavigate();
  const { data: projects } = useProjects();
  const [reveal, setReveal] = useState<{ seq: number } | null>(null);
  const pane = useRef<HTMLDivElement>(null);
  const offline = useUiStore((state) => state.connection !== "open");
  const [resuming, setResuming] = useState(false);
  const [resumeError, setResumeError] = useState("");

  useEffect(() => sseClient.registerOpenAgent(agent.agent_id), [agent.agent_id]);
  useHeldProjection(agent.agent_id, agent);
  useMarkReplyOpened(agent);

  // The pane is one grid column wide and deliberately carries less than the agent
  // screen, so no viewer opens here: a file link takes the pane's existing route
  // to the full surface, with the file already open (FS-03.R53).
  const openOnAgentScreen = (link: FileLink | null) => {
    if (!link) return;
    const query = writeFileTarget(new URLSearchParams(), CONVERSATION_FILE_KEYS, link);
    navigate(`/agent/${agent.agent_id}?${query}`);
  };

  return (
    <div ref={pane} className="dashboard-chat-pane" data-slot="chat-pane" data-agent-pane={agent.agent_id}>
      {sideChatParent && <>
        <p><strong>{agent.name}</strong> · {agentStatus(agent).label}</p>
        <SideChatControls agent={agent} parentName={sideChatParent.name} parentPath={sideChatDesktopPath} offline={offline}
          onPromoted={() => navigate(`/agent/${encodeURIComponent(agent.agent_id)}`)} reveal={(seq) => {
          setReveal({ seq });
          requestAnimationFrame(() => pane.current?.querySelector(`[data-seq="${seq}"]`)?.scrollIntoView?.({ block: "nearest" }));
        }} />
      </>}
      <RevealInFinderProvider agentId={agent.agent_id}>
        <TranscriptView
          agentId={agent.agent_id}
          events={events}
          sharedRoot={projects?.[agent.project]?.resource_dir ?? ""}
          sourceActive={!agent.archived}
          forkActionsEnabled={agent.interface === "chat" && !agent.archived}
          busy={agent.state === "busy"}
          onOpenFile={openOnAgentScreen}
          taskControl={agent.running && Boolean(agent.runtime_capabilities?.background_task_stop)}
          reveal={reveal}
        />
      </RevealInFinderProvider>
      <div className="dashboard-chat-composer">
        <p className="dashboard-chat-recipient" title={agent.name}>{agent.name}</p>
        {(!sideChatParent || agent.running) && <Composer agentId={agent.agent_id} busy={agent.state === "busy" || agent.state === "waiting_input"} variant="dashboard" attachmentCapabilities={agent.attachment_capabilities} />}
        {sideChatParent && !agent.running && <button type="button" className="ad-button-primary" disabled={offline || resuming} onClick={() => {
          setResuming(true);
          setResumeError("");
          void resumeAgent(agent.agent_id).catch((failure: Error) => setResumeError(failure.message)).finally(() => setResuming(false));
        }}>Resume {agent.name}</button>}
        {resumeError && <p role="alert">{resumeError}</p>}
      </div>
    </div>
  );
}
