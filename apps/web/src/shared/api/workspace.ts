import { requestJson } from "./http";
import type {
  AnnotationItem,
  BoardWidgetConfig,
  BoardWidgetSpec,
  SegmentFilterRule,
  SegmentItem,
  WebsiteItem,
  WorkspaceBoardItem,
  WorkspaceLinkHitItem,
  WorkspaceLinkItem,
} from "./types";

export function listWebsites(token: string): Promise<{ items: WebsiteItem[] }> {
  return requestJson<{ items: WebsiteItem[] }>("/v1/workspace/website/me", {}, token);
}

export function createWebsite(
  token: string,
  payload: { name: string; domain: string; report_timezone?: string; team_id?: string | null },
): Promise<WebsiteItem> {
  return requestJson<WebsiteItem>(
    "/v1/workspace/website/me",
    {
      method: "POST",
      body: JSON.stringify(payload),
    },
    token,
  );
}

export function updateWebsite(
  token: string,
  websiteId: string,
  payload: { name?: string; domain?: string; report_timezone?: string },
): Promise<WebsiteItem> {
  return requestJson<WebsiteItem>(
    `/v1/workspace/website/me/${websiteId}`,
    {
      method: "PATCH",
      body: JSON.stringify(payload),
    },
    token,
  );
}

export function deleteWebsite(token: string, websiteId: string): Promise<{ ok: boolean }> {
  return requestJson<{ ok: boolean }>(`/v1/workspace/website/me/${websiteId}`, { method: "DELETE" }, token);
}

export function resetWebsiteData(token: string, websiteId: string): Promise<WebsiteItem> {
  return requestJson<WebsiteItem>(`/v1/workspace/website/me/${websiteId}/reset`, { method: "POST" }, token);
}

export function updateWebsiteShare(token: string, websiteId: string, enabled: boolean): Promise<WebsiteItem> {
  return requestJson<WebsiteItem>(
    `/v1/workspace/website/me/${websiteId}/share`,
    {
      method: "PATCH",
      body: JSON.stringify({ enabled }),
    },
    token,
  );
}

export function assignWebsiteTeam(token: string, websiteId: string, teamId: string | null): Promise<WebsiteItem> {
  return requestJson<WebsiteItem>(
    `/v1/workspace/website/me/${websiteId}/team`,
    {
      method: "PATCH",
      body: JSON.stringify({ team_id: teamId }),
    },
    token,
  );
}

export function listAdminWebsites(
  token: string,
  limit = 200,
  offset = 0,
): Promise<{ items: WebsiteItem[]; total: number }> {
  const qs = new URLSearchParams({ limit: String(limit), offset: String(offset) });
  return requestJson<{ items: WebsiteItem[]; total: number }>(`/v1/workspace/website/admin?${qs}`, {}, token);
}

export function adminUpdateWebsite(
  token: string,
  websiteId: string,
  payload: { name?: string; domain?: string; report_timezone?: string },
): Promise<WebsiteItem> {
  return requestJson<WebsiteItem>(
    `/v1/workspace/website/admin/${websiteId}`,
    {
      method: "PATCH",
      body: JSON.stringify(payload),
    },
    token,
  );
}

export function adminTransferWebsite(
  token: string,
  websiteId: string,
  payload: { user_id: string; team_id: string | null },
): Promise<WebsiteItem> {
  return requestJson<WebsiteItem>(
    `/v1/workspace/website/admin/${websiteId}/transfer`,
    {
      method: "PATCH",
      headers: { "X-Umami-Confirm": "workspace.website.write" },
      body: JSON.stringify(payload),
    },
    token,
  );
}

export function adminUpdateWebsiteShare(token: string, websiteId: string, enabled: boolean): Promise<WebsiteItem> {
  return requestJson<WebsiteItem>(
    `/v1/workspace/website/admin/${websiteId}/share`,
    {
      method: "PATCH",
      body: JSON.stringify({ enabled }),
    },
    token,
  );
}

export function adminResetWebsiteData(token: string, websiteId: string): Promise<WebsiteItem> {
  return requestJson<WebsiteItem>(
    `/v1/workspace/website/admin/${websiteId}/reset`,
    {
      method: "POST",
      headers: { "X-Umami-Confirm": "workspace.website.write" },
    },
    token,
  );
}

export function adminDeleteWebsite(token: string, websiteId: string): Promise<{ ok: boolean }> {
  return requestJson<{ ok: boolean }>(
    `/v1/workspace/website/admin/${websiteId}`,
    {
      method: "DELETE",
      headers: { "X-Umami-Confirm": "workspace.website.write" },
    },
    token,
  );
}


export function listSegments(token: string, websiteId: string, kind?: "segment" | "cohort"): Promise<{ items: SegmentItem[] }> {
  const qs = kind ? `?kind=${kind}` : "";
  return requestJson<{ items: SegmentItem[] }>(`/v1/workspace/segment/me/${websiteId}/segments${qs}`, {}, token);
}

export function createSegment(
  token: string,
  websiteId: string,
  payload: {
    kind: "segment" | "cohort";
    name: string;
    parameters: { filters: SegmentFilterRule[]; date_range_days?: number };
  },
): Promise<SegmentItem> {
  return requestJson<SegmentItem>(
    `/v1/workspace/segment/me/${websiteId}/segments`,
    {
      method: "POST",
      body: JSON.stringify(payload),
    },
    token,
  );
}

export function deleteSegment(token: string, websiteId: string, segmentId: string): Promise<{ ok: boolean }> {
  return requestJson<{ ok: boolean }>(`/v1/workspace/segment/me/${websiteId}/segments/${segmentId}`, { method: "DELETE" }, token);
}

export function listAnnotations(token: string, websiteId: string): Promise<{ items: AnnotationItem[] }> {
  return requestJson<{ items: AnnotationItem[] }>(`/v1/workspace/segment/me/${websiteId}/annotations`, {}, token);
}

export function createAnnotation(
  token: string,
  websiteId: string,
  payload: { event_date: string; title: string; note: string },
): Promise<AnnotationItem> {
  return requestJson<AnnotationItem>(
    `/v1/workspace/segment/me/${websiteId}/annotations`,
    {
      method: "POST",
      body: JSON.stringify(payload),
    },
    token,
  );
}

export function deleteAnnotation(token: string, websiteId: string, annotationId: string): Promise<{ ok: boolean }> {
  return requestJson<{ ok: boolean }>(
    `/v1/workspace/segment/me/${websiteId}/annotations/${annotationId}`,
    { method: "DELETE" },
    token,
  );
}


export function listWorkspaceLinks(
  token: string,
  websiteId: string,
  kind?: "link" | "pixel",
): Promise<{ items: WorkspaceLinkItem[] }> {
  const qs = kind ? `?kind=${kind}` : "";
  return requestJson<{ items: WorkspaceLinkItem[] }>(`/v1/workspace/link/me/${websiteId}${qs}`, {}, token);
}

export function createWorkspaceLink(
  token: string,
  websiteId: string,
  payload: { kind: "link" | "pixel"; name: string; slug?: string; target_url?: string },
): Promise<WorkspaceLinkItem> {
  return requestJson<WorkspaceLinkItem>(
    `/v1/workspace/link/me/${websiteId}`,
    {
      method: "POST",
      body: JSON.stringify(payload),
    },
    token,
  );
}

export function updateWorkspaceLink(
  token: string,
  websiteId: string,
  linkId: string,
  payload: { name?: string; target_url?: string; enabled?: boolean },
): Promise<WorkspaceLinkItem> {
  return requestJson<WorkspaceLinkItem>(
    `/v1/workspace/link/me/${websiteId}/${linkId}`,
    {
      method: "PATCH",
      body: JSON.stringify(payload),
    },
    token,
  );
}

export function deleteWorkspaceLink(token: string, websiteId: string, linkId: string): Promise<{ ok: boolean }> {
  return requestJson<{ ok: boolean }>(`/v1/workspace/link/me/${websiteId}/${linkId}`, { method: "DELETE" }, token);
}

export function listWorkspaceLinkHits(
  token: string,
  websiteId: string,
  linkId: string,
): Promise<{ items: WorkspaceLinkHitItem[] }> {
  return requestJson<{ items: WorkspaceLinkHitItem[] }>(
    `/v1/workspace/link/me/${websiteId}/${linkId}/hits`,
    {},
    token,
  );
}

export function listWorkspaceBoards(
  token: string,
  websiteId: string,
): Promise<{ items: WorkspaceBoardItem[]; catalog: BoardWidgetSpec[] }> {
  return requestJson<{ items: WorkspaceBoardItem[]; catalog: BoardWidgetSpec[] }>(
    `/v1/workspace/board/me/${websiteId}`,
    {},
    token,
  );
}

export function createWorkspaceBoard(
  token: string,
  websiteId: string,
  payload: { name: string; description?: string; widgets: BoardWidgetConfig[] },
): Promise<WorkspaceBoardItem> {
  return requestJson<WorkspaceBoardItem>(
    `/v1/workspace/board/me/${websiteId}`,
    {
      method: "POST",
      body: JSON.stringify(payload),
    },
    token,
  );
}

export function updateWorkspaceBoard(
  token: string,
  websiteId: string,
  boardId: string,
  payload: { name?: string; description?: string; widgets?: BoardWidgetConfig[] },
): Promise<WorkspaceBoardItem> {
  return requestJson<WorkspaceBoardItem>(
    `/v1/workspace/board/me/${websiteId}/${boardId}`,
    {
      method: "PATCH",
      body: JSON.stringify(payload),
    },
    token,
  );
}

export function deleteWorkspaceBoard(token: string, websiteId: string, boardId: string): Promise<{ ok: boolean }> {
  return requestJson<{ ok: boolean }>(`/v1/workspace/board/me/${websiteId}/${boardId}`, { method: "DELETE" }, token);
}

