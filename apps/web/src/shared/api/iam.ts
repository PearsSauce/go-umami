import { requestJson } from "./http";
import type {
  APIKeyItem,
  AuthProvidersResponse,
  IssuedAPIKeyResponse,
  LoginResponse,
  Security2FAStatus,
  StepUpTicketResponse,
  SystemRole,
  TeamAdminView,
  TeamMemberDetail,
  TeamMembershipView,
  TeamRole,
  TeamWebsiteItem,
  TOTPEnableResponse,
  TOTPEnrollmentResponse,
  UserProfile,
} from "./types";

export function fetchAuthProviders(): Promise<AuthProvidersResponse> {
  return requestJson<AuthProvidersResponse>("/v1/iam/authn/me/providers");
}


export function startOIDCLink(token: string, returnTo = "/settings"): Promise<{ authorize_url: string }> {
  return requestJson<{ authorize_url: string }>(
    "/v1/iam/authn/me/oidc/link/start",
    {
      method: "POST",
      body: JSON.stringify({ return_to: returnTo }),
    },
    token,
  );
}

export function unlinkExternalIdentity(token: string, provider: string): Promise<{ ok: boolean }> {
  return requestJson<{ ok: boolean }>(
    `/v1/iam/user/me/identities/${encodeURIComponent(provider)}`,
    { method: "DELETE" },
    token,
  );
}

export function loginWithPassword(username: string, password: string): Promise<LoginResponse> {
  return requestJson<LoginResponse>("/v1/iam/authn/me/login", {
    method: "POST",
    body: JSON.stringify({ username, password }),
  });
}

export function registerWithPassword(username: string, password: string): Promise<LoginResponse> {
  return requestJson<LoginResponse>("/v1/iam/authn/me/register", {
    method: "POST",
    body: JSON.stringify({ username, password }),
  });
}

export function logoutSession(token: string): Promise<{ ok: boolean }> {
  return requestJson<{ ok: boolean }>("/v1/iam/authn/me/logout", { method: "POST" }, token);
}

export function fetchMyProfile(token: string): Promise<UserProfile> {
  return requestJson<UserProfile>("/v1/iam/user/me", {}, token);
}

export function changeMyPassword(
  token: string,
  payload: { current_password: string; new_password: string },
): Promise<{ ok: boolean }> {
  return requestJson<{ ok: boolean }>(
    "/v1/iam/user/me/password",
    {
      method: "PATCH",
      body: JSON.stringify(payload),
    },
    token,
  );
}

export function adminListUsers(
  token: string,
  params?: { q?: string; limit?: number; offset?: number },
): Promise<{ items: UserProfile[]; total: number }> {
  const qs = new URLSearchParams();
  if (params?.q) qs.set("q", params.q);
  if (params?.limit) qs.set("limit", String(params.limit));
  if (params?.offset) qs.set("offset", String(params.offset));
  const suffix = qs.toString() ? `?${qs}` : "";
  return requestJson<{ items: UserProfile[]; total: number }>(`/v1/iam/user/admin${suffix}`, {}, token);
}

export function adminCreateUser(
  token: string,
  payload: { username: string; password: string; role: SystemRole },
): Promise<UserProfile> {
  return requestJson<UserProfile>(
    "/v1/iam/user/admin",
    {
      method: "POST",
      body: JSON.stringify(payload),
    },
    token,
  );
}

export function adminUpdateUser(
  token: string,
  userId: string,
  payload: { role?: SystemRole; disabled?: boolean; password?: string },
): Promise<UserProfile> {
  return requestJson<UserProfile>(
    `/v1/iam/user/admin/${userId}`,
    {
      method: "PATCH",
      body: JSON.stringify(payload),
    },
    token,
  );
}

export function adminDeleteUser(token: string, userId: string): Promise<{ ok: boolean }> {
  return requestJson<{ ok: boolean }>(`/v1/iam/user/admin/${userId}`, { method: "DELETE" }, token);
}


export function listMyTeams(token: string): Promise<{ items: TeamMembershipView[] }> {
  return requestJson<{ items: TeamMembershipView[] }>("/v1/iam/team/me", {}, token);
}

export function createTeam(token: string, name: string): Promise<TeamMembershipView> {
  return requestJson<TeamMembershipView>(
    "/v1/iam/team/me",
    {
      method: "POST",
      body: JSON.stringify({ name }),
    },
    token,
  );
}

export function deleteMyTeam(token: string, teamId: string): Promise<{ ok: boolean; detached_websites: number }> {
  return requestJson<{ ok: boolean; detached_websites: number }>(
    `/v1/iam/team/me/${teamId}`,
    {
      method: "DELETE",
      headers: { "X-Umami-Confirm": "me.iam.team.write" },
    },
    token,
  );
}

export function joinTeamByCode(token: string, accessCode: string): Promise<TeamMembershipView> {
  return requestJson<TeamMembershipView>(
    "/v1/iam/team/me/memberships",
    {
      method: "POST",
      body: JSON.stringify({ access_code: accessCode }),
    },
    token,
  );
}

export function listTeamMembers(token: string, teamId: string): Promise<{ items: TeamMemberDetail[] }> {
  return requestJson<{ items: TeamMemberDetail[] }>(`/v1/iam/team/me/${teamId}/members`, {}, token);
}

export function listTeamWebsites(token: string, teamId: string): Promise<{ items: TeamWebsiteItem[] }> {
  return requestJson<{ items: TeamWebsiteItem[] }>(`/v1/iam/team/me/${teamId}/websites`, {}, token);
}

export function addTeamMember(
  token: string,
  teamId: string,
  username: string,
  role: TeamRole,
): Promise<TeamMemberDetail> {
  return requestJson<TeamMemberDetail>(
    `/v1/iam/team/me/${teamId}/members`,
    {
      method: "POST",
      body: JSON.stringify({ username, role }),
    },
    token,
  );
}

export function updateTeamMemberRole(
  token: string,
  teamId: string,
  userId: string,
  role: TeamRole,
): Promise<TeamMemberDetail> {
  return requestJson<TeamMemberDetail>(
    `/v1/iam/team/me/${teamId}/members/${userId}`,
    {
      method: "PATCH",
      body: JSON.stringify({ role }),
    },
    token,
  );
}

export function removeTeamMember(token: string, teamId: string, userId: string): Promise<{ ok: boolean }> {
  return requestJson<{ ok: boolean }>(`/v1/iam/team/me/${teamId}/members/${userId}`, { method: "DELETE" }, token);
}

export function rotateTeamAccessCode(token: string, teamId: string): Promise<TeamMembershipView> {
  return requestJson<TeamMembershipView>(`/v1/iam/team/me/${teamId}/access-code`, { method: "POST" }, token);
}

export function listAdminTeams(
  token: string,
  limit = 100,
  offset = 0,
): Promise<{ items: TeamAdminView[]; total: number }> {
  const qs = new URLSearchParams({ limit: String(limit), offset: String(offset) });
  return requestJson<{ items: TeamAdminView[]; total: number }>(`/v1/iam/team/admin?${qs}`, {}, token);
}

export function adminListTeamMembers(token: string, teamId: string): Promise<{ items: TeamMemberDetail[] }> {
  return requestJson<{ items: TeamMemberDetail[] }>(`/v1/iam/team/admin/${teamId}/members`, {}, token);
}

export function adminListTeamWebsites(token: string, teamId: string): Promise<{ items: TeamWebsiteItem[] }> {
  return requestJson<{ items: TeamWebsiteItem[] }>(`/v1/iam/team/admin/${teamId}/websites`, {}, token);
}

export function adminAddTeamMember(
  token: string,
  teamId: string,
  username: string,
  role: TeamRole,
): Promise<TeamMemberDetail> {
  return requestJson<TeamMemberDetail>(
    `/v1/iam/team/admin/${teamId}/members`,
    {
      method: "POST",
      body: JSON.stringify({ username, role }),
    },
    token,
  );
}

export function adminUpdateTeamMemberRole(
  token: string,
  teamId: string,
  userId: string,
  role: TeamRole,
): Promise<TeamMemberDetail> {
  return requestJson<TeamMemberDetail>(
    `/v1/iam/team/admin/${teamId}/members/${userId}`,
    {
      method: "PATCH",
      body: JSON.stringify({ role }),
    },
    token,
  );
}

export function adminRemoveTeamMember(token: string, teamId: string, userId: string): Promise<{ ok: boolean }> {
  return requestJson<{ ok: boolean }>(`/v1/iam/team/admin/${teamId}/members/${userId}`, { method: "DELETE" }, token);
}

export function adminRotateTeamAccessCode(token: string, teamId: string): Promise<TeamMembershipView> {
  return requestJson<TeamMembershipView>(`/v1/iam/team/admin/${teamId}/access-code`, { method: "POST" }, token);
}

export function adminDeleteTeam(token: string, teamId: string): Promise<{ ok: boolean; detached_websites: number }> {
  return requestJson<{ ok: boolean; detached_websites: number }>(
    `/v1/iam/team/admin/${teamId}`,
    {
      method: "DELETE",
      headers: { "X-Umami-Confirm": "iam.team.write" },
    },
    token,
  );
}


export function listAPIKeys(token: string): Promise<{ items: APIKeyItem[] }> {
  return requestJson<{ items: APIKeyItem[] }>("/v1/iam/apikey/me", {}, token);
}

export function createAPIKey(
  token: string,
  payload: { name: string; scopes: string[]; website_ids?: string[]; expires_in_days?: number },
): Promise<IssuedAPIKeyResponse> {
  return requestJson<IssuedAPIKeyResponse>(
    "/v1/iam/apikey/me",
    {
      method: "POST",
      body: JSON.stringify(payload),
    },
    token,
  );
}

export function revokeAPIKey(token: string, keyId: string): Promise<{ ok: boolean }> {
  return requestJson<{ ok: boolean }>(`/v1/iam/apikey/me/${keyId}`, { method: "DELETE" }, token);
}


export function getSecurity2FAStatus(token: string): Promise<Security2FAStatus> {
  return requestJson<Security2FAStatus>("/v1/iam/security/me/2fa/status", {}, token);
}

export function enrollSecurityTOTP(token: string, account?: string): Promise<TOTPEnrollmentResponse> {
  return requestJson<TOTPEnrollmentResponse>(
    "/v1/iam/security/me/2fa/enroll",
    {
      method: "POST",
      body: JSON.stringify({ account: account || "" }),
    },
    token,
  );
}

export function enableSecurityTOTP(token: string, code: string): Promise<TOTPEnableResponse> {
  return requestJson<TOTPEnableResponse>(
    "/v1/iam/security/me/2fa/enable",
    {
      method: "POST",
      body: JSON.stringify({ code }),
    },
    token,
  );
}

export function verifySecurityFactor(
  token: string,
  method: "totp" | "recovery_code",
  code: string,
): Promise<{ verified: boolean; method: string }> {
  return requestJson<{ verified: boolean; method: string }>(
    "/v1/iam/security/me/2fa/verify",
    {
      method: "POST",
      body: JSON.stringify({ method, code }),
    },
    token,
  );
}

export function issueStepUpTicket(
  token: string,
  payload: { scene: string; method: "totp" | "recovery_code"; code: string },
): Promise<StepUpTicketResponse> {
  return requestJson<StepUpTicketResponse>(
    "/v1/iam/security/me/step-up",
    {
      method: "POST",
      body: JSON.stringify(payload),
    },
    token,
  );
}

export function disableSecurityTOTP(token: string, stepUpTicket: string): Promise<{ enabled: boolean }> {
  return requestJson<{ enabled: boolean }>(
    "/v1/iam/security/me/2fa/disable",
    {
      method: "POST",
      headers: {
        "X-Umami-Confirm": "me.iam.security.write",
        "X-Umami-Step-Up": stepUpTicket,
      },
    },
    token,
  );
}

