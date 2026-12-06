// Swarm endpoints on the local gateway.

import { http } from "./http";
import type { SwarmStatus } from "./types";

export function swarmPath(workspaceId: string, sessionId: string): string {
  return `/api/workspaces/${encodeURIComponent(workspaceId)}/sessions/${encodeURIComponent(sessionId)}/swarm`;
}

export function getSwarmStatus(workspaceId: string, sessionId: string): Promise<SwarmStatus> {
  return http.get<SwarmStatus>(swarmPath(workspaceId, sessionId));
}

export function setSwarmTask(workspaceId: string, sessionId: string, task: string): Promise<void> {
  return http.post<void>(swarmPath(workspaceId, sessionId), { task });
}
