import { Button, Card, Chip } from "@heroui/react";
import { useCallback, useEffect, useState } from "react";

import {
  addTeamMember,
  assignWebsiteTeam,
  createTeam,
  joinTeamByCode,
  listMyTeams,
  listTeamMembers,
  removeTeamMember,
  rotateTeamAccessCode,
  type TeamMemberDetail,
  type TeamMembershipView,
  type TeamRole,
  updateTeamMemberRole,
  type WebsiteItem,
} from "../../../shared/apiClient";

const ROLE_LABELS: Record<TeamRole, string> = {
  "team-owner": "所有者 (team-owner)",
  "team-manager": "管理员 (team-manager)",
  "team-member": "协作写手 (team-member)",
  "team-view-only": "只读访客 (team-view-only)",
};

function roleChipColor(role: TeamRole): "accent" | "success" | "default" | "warning" {
  switch (role) {
    case "team-owner":
      return "accent";
    case "team-manager":
      return "success";
    case "team-view-only":
      return "warning";
    default:
      return "default";
  }
}

export interface TeamWorkspaceProps {
  token: string;
  currentUserId: string;
  websites: WebsiteItem[];
  onWebsitesChanged: () => Promise<void>;
}

export function TeamWorkspace({ token, currentUserId, websites, onWebsitesChanged }: TeamWorkspaceProps) {
  const [teams, setTeams] = useState<TeamMembershipView[]>([]);
  const [selectedTeamId, setSelectedTeamId] = useState<string>("");
  const [members, setMembers] = useState<TeamMemberDetail[]>([]);
  const [teamName, setTeamName] = useState("增长分析团队");
  const [joinCode, setJoinCode] = useState("");
  const [inviteUsername, setInviteUsername] = useState("analyst");
  const [inviteRole, setInviteRole] = useState<TeamRole>("team-view-only");
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  const loadTeams = useCallback(async () => {
    try {
      const res = await listMyTeams(token);
      setTeams(res.items);
      setSelectedTeamId((prev) => {
        if (prev && res.items.some((t) => t.id === prev)) return prev;
        return res.items[0]?.id ?? "";
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载团队列表失败");
    }
  }, [token]);

  const loadMembers = useCallback(
    async (teamId: string) => {
      if (!teamId) {
        setMembers([]);
        return;
      }
      try {
        const res = await listTeamMembers(token, teamId);
        setMembers(res.items);
      } catch (err) {
        setError(err instanceof Error ? err.message : "加载团队成员失败");
      }
    },
    [token],
  );

  useEffect(() => {
    void loadTeams();
  }, [loadTeams]);

  useEffect(() => {
    if (selectedTeamId) {
      void loadMembers(selectedTeamId);
    } else {
      setMembers([]);
    }
  }, [selectedTeamId, loadMembers]);

  const selectedTeam = teams.find((t) => t.id === selectedTeamId) ?? null;
  const canManage = selectedTeam?.role === "team-owner" || selectedTeam?.role === "team-manager";
  const isOwner = selectedTeam?.role === "team-owner";

  const handleCreateTeam = async () => {
    if (!teamName.trim()) return;
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      const created = await createTeam(token, teamName.trim());
      setTeamName("");
      setNotice(`已创建团队「${created.name}」，邀请码：${created.access_code ?? "-"}`);
      await loadTeams();
      setSelectedTeamId(created.id);
    } catch (err) {
      setError(err instanceof Error ? err.message : "创建团队失败");
    } finally {
      setBusy(false);
    }
  };

  const handleJoinByCode = async () => {
    if (!joinCode.trim()) return;
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      const joined = await joinTeamByCode(token, joinCode.trim());
      setJoinCode("");
      setNotice(`已加入团队「${joined.name}」（角色：${joined.role}）`);
      await loadTeams();
      setSelectedTeamId(joined.id);
      await onWebsitesChanged();
    } catch (err) {
      setError(err instanceof Error ? err.message : "凭邀请码加入团队失败");
    } finally {
      setBusy(false);
    }
  };

  const handleInviteMember = async () => {
    if (!selectedTeam || !inviteUsername.trim()) return;
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      const added = await addTeamMember(token, selectedTeam.id, inviteUsername.trim(), inviteRole);
      setNotice(`已将成员 ${added.username} 加入「${selectedTeam.name}」（角色：${added.role}）`);
      await loadMembers(selectedTeam.id);
    } catch (err) {
      setError(err instanceof Error ? err.message : "邀请成员失败");
    } finally {
      setBusy(false);
    }
  };

  const handleRoleChange = async (member: TeamMemberDetail, nextRole: TeamRole) => {
    if (!selectedTeam || member.role === nextRole) return;
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      const updated = await updateTeamMemberRole(token, selectedTeam.id, member.user_id, nextRole);
      setNotice(`已更新 ${updated.username} 的角色为 ${updated.role}`);
      await loadMembers(selectedTeam.id);
    } catch (err) {
      setError(err instanceof Error ? err.message : "更新成员角色失败");
    } finally {
      setBusy(false);
    }
  };

  const handleRemoveMember = async (member: TeamMemberDetail) => {
    if (!selectedTeam) return;
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      await removeTeamMember(token, selectedTeam.id, member.user_id);
      setNotice(`已移出成员 ${member.username}`);
      await loadTeams();
      await loadMembers(selectedTeam.id);
      await onWebsitesChanged();
    } catch (err) {
      setError(err instanceof Error ? err.message : "移出成员失败");
    } finally {
      setBusy(false);
    }
  };

  const handleRotateCode = async () => {
    if (!selectedTeam) return;
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      const updated = await rotateTeamAccessCode(token, selectedTeam.id);
      setNotice(`已轮换「${updated.name}」邀请码，新码：${updated.access_code ?? "-"}`);
      await loadTeams();
    } catch (err) {
      setError(err instanceof Error ? err.message : "重置邀请码失败");
    } finally {
      setBusy(false);
    }
  };

  const handleAssignSite = async (site: WebsiteItem, targetTeamId: string | null) => {
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      await assignWebsiteTeam(token, site.ID, targetTeamId);
      setNotice(
        targetTeamId
          ? `站点「${site.Name}」已绑定至当前团队，团队成员即时可见`
          : `站点「${site.Name}」已解绑回个人空间`,
      );
      await onWebsitesChanged();
    } catch (err) {
      setError(err instanceof Error ? err.message : "变更站点团队归属失败");
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="flex flex-col gap-5">
      {notice && (
        <div className="rounded-xl border border-success/40 bg-success/10 px-4 py-2.5 text-xs text-foreground">
          {notice}
        </div>
      )}
      {error && (
        <div className="rounded-xl border border-danger/40 bg-danger/10 px-4 py-2.5 text-xs text-danger">{error}</div>
      )}

      <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
        <Card className="border border-border">
          <Card.Header>
            <Card.Title className="text-base">创建协作团队（iam.team）</Card.Title>
            <Card.Description>创建者自动成为 team-owner 并生成 16 位随机邀请码</Card.Description>
          </Card.Header>
          <Card.Content className="flex flex-col gap-3 sm:flex-row">
            <input
              aria-label="新团队名称"
              placeholder="输入团队名称"
              value={teamName}
              onChange={(e) => setTeamName(e.target.value)}
              className="flex-1 rounded-lg border border-border bg-surface px-3 py-2 text-sm text-foreground outline-none focus:border-accent"
            />
            <Button size="sm" variant="primary" isDisabled={busy} onPress={() => void handleCreateTeam()}>
              创建团队
            </Button>
          </Card.Content>
        </Card>

        <Card className="border border-border">
          <Card.Header>
            <Card.Title className="text-base">凭邀请码加入团队</Card.Title>
            <Card.Description>调用 POST /v1/iam/team/me/memberships，默认授予 team-member 角色</Card.Description>
          </Card.Header>
          <Card.Content className="flex flex-col gap-3 sm:flex-row">
            <input
              aria-label="团队邀请码"
              placeholder="输入 16 位邀请码"
              value={joinCode}
              onChange={(e) => setJoinCode(e.target.value)}
              className="flex-1 rounded-lg border border-border bg-surface px-3 py-2 font-mono text-sm text-foreground outline-none focus:border-accent"
            />
            <Button size="sm" variant="secondary" isDisabled={busy} onPress={() => void handleJoinByCode()}>
              加入团队
            </Button>
          </Card.Content>
        </Card>
      </div>

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-3">
        <Card className="border border-border">
          <Card.Header>
            <Card.Title className="text-base">我的团队（{teams.length}）</Card.Title>
            <Card.Description>邀请码仅对 team-owner 与 team-manager 可见</Card.Description>
          </Card.Header>
          <Card.Content className="flex flex-col gap-2">
            {teams.map((t) => {
              const active = t.id === selectedTeamId;
              return (
                <button
                  key={t.id}
                  type="button"
                  onClick={() => setSelectedTeamId(t.id)}
                  className={`flex flex-col gap-1.5 rounded-lg border p-3 text-left transition ${
                    active ? "border-accent bg-accent/10" : "border-border bg-surface hover:border-accent/50"
                  }`}
                >
                  <div className="flex items-center justify-between gap-2">
                    <span className="truncate text-sm font-medium text-foreground">{t.name}</span>
                    <Chip color={roleChipColor(t.role)} variant="soft" size="sm">
                      <Chip.Label>{t.role}</Chip.Label>
                    </Chip>
                  </div>
                  {t.access_code && (
                    <span className="font-mono text-[11px] text-muted">邀请码：{t.access_code}</span>
                  )}
                </button>
              );
            })}
            {teams.length === 0 && (
              <div className="rounded-lg border border-dashed border-border p-4 text-center text-xs text-muted">
                当前未加入任何团队，可在上方创建或凭邀请码加入。
              </div>
            )}
          </Card.Content>
        </Card>

        <div className="flex flex-col gap-4 lg:col-span-2">
          {selectedTeam ? (
            <>
              <Card className="border border-border">
                <Card.Header className="flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between">
                  <div>
                    <Card.Title className="text-base">团队成员与四级 RBAC：{selectedTeam.name}</Card.Title>
                    <Card.Description>
                      您的角色：{ROLE_LABELS[selectedTeam.role]}
                      {selectedTeam.access_code ? ` · 邀请码 ${selectedTeam.access_code}` : ""}
                    </Card.Description>
                  </div>
                  {canManage && (
                    <Button size="sm" variant="secondary" isDisabled={busy} onPress={() => void handleRotateCode()}>
                      重置邀请码
                    </Button>
                  )}
                </Card.Header>
                <Card.Content className="flex flex-col gap-4">
                  {canManage && (
                    <div className="flex flex-col gap-2 rounded-lg border border-border/70 bg-surface p-3 sm:flex-row sm:items-center">
                      <input
                        aria-label="被邀请用户名"
                        placeholder="输入系统已有用户名（如 analyst）"
                        value={inviteUsername}
                        onChange={(e) => setInviteUsername(e.target.value)}
                        className="flex-1 rounded-lg border border-border bg-background px-3 py-1.5 text-xs text-foreground outline-none focus:border-accent"
                      />
                      <select
                        aria-label="授予角色"
                        value={inviteRole}
                        onChange={(e) => setInviteRole(e.target.value as TeamRole)}
                        className="rounded-lg border border-border bg-background px-2.5 py-1.5 text-xs text-foreground outline-none focus:border-accent"
                      >
                        {isOwner && <option value="team-owner">team-owner</option>}
                        <option value="team-manager">team-manager</option>
                        <option value="team-member">team-member</option>
                        <option value="team-view-only">team-view-only</option>
                      </select>
                      <Button size="sm" variant="primary" isDisabled={busy} onPress={() => void handleInviteMember()}>
                        添加成员
                      </Button>
                    </div>
                  )}

                  <div className="divide-y divide-border/60 rounded-lg border border-border">
                    {members.map((m) => {
                      const isSelf = m.user_id === currentUserId;
                      const canEditThisMember =
                        isOwner ||
                        (selectedTeam.role === "team-manager" &&
                          (m.role === "team-member" || m.role === "team-view-only"));
                      return (
                        <div key={m.id} className="flex flex-wrap items-center justify-between gap-2 px-3 py-2.5 text-xs">
                          <div className="flex items-center gap-2">
                            <span className="font-mono font-medium text-foreground">
                              {m.username || m.user_id.slice(0, 8)}
                            </span>
                            {isSelf && (
                              <Chip color="default" variant="secondary" size="sm">
                                <Chip.Label>当前账号</Chip.Label>
                              </Chip>
                            )}
                            <Chip color={roleChipColor(m.role)} variant="soft" size="sm">
                              <Chip.Label>{m.role}</Chip.Label>
                            </Chip>
                          </div>
                          <div className="flex items-center gap-2">
                            {canEditThisMember && !isSelf && (
                              <select
                                aria-label={`调整 ${m.username} 角色`}
                                value={m.role}
                                onChange={(e) => void handleRoleChange(m, e.target.value as TeamRole)}
                                className="rounded-md border border-border bg-surface px-2 py-1 text-xs text-foreground"
                              >
                                {isOwner && <option value="team-owner">team-owner</option>}
                                <option value="team-manager">team-manager</option>
                                <option value="team-member">team-member</option>
                                <option value="team-view-only">team-view-only</option>
                              </select>
                            )}
                            {(canEditThisMember || isSelf) && (
                              <Button
                                size="sm"
                                variant="tertiary"
                                isDisabled={busy}
                                onPress={() => void handleRemoveMember(m)}
                              >
                                {isSelf ? "退出" : "移出"}
                              </Button>
                            )}
                          </div>
                        </div>
                      );
                    })}
                  </div>
                </Card.Content>
              </Card>

              <Card className="border border-border">
                <Card.Header>
                  <Card.Title className="text-base">团队站点资产授权（workspace.website）</Card.Title>
                  <Card.Description>
                    将站点绑定至「{selectedTeam.name}」后，全部团队成员（含 team-view-only）可查看大盘，仅写角色可开关公开分享。
                  </Card.Description>
                </Card.Header>
                <Card.Content>
                  <div className="divide-y divide-border/60 rounded-lg border border-border">
                    {websites.map((site) => {
                      const boundToThisTeam = site.TeamID === selectedTeam.id;
                      return (
                        <div key={site.ID} className="flex flex-wrap items-center justify-between gap-2 px-3 py-2.5 text-xs">
                          <div className="flex flex-wrap items-center gap-2">
                            <span className="font-medium text-foreground">{site.Name}</span>
                            <span className="font-mono text-muted">{site.Domain}</span>
                            <Chip color={boundToThisTeam ? "success" : "default"} variant="soft" size="sm">
                              <Chip.Label>{boundToThisTeam ? "已绑定本团队" : site.TeamID ? "其他团队" : "个人站点"}</Chip.Label>
                            </Chip>
                          </div>
                          {boundToThisTeam ? (
                            <Button
                              size="sm"
                              variant="secondary"
                              isDisabled={busy || selectedTeam.role === "team-view-only"}
                              onPress={() => void handleAssignSite(site, null)}
                            >
                              解绑回个人
                            </Button>
                          ) : (
                            <Button
                              size="sm"
                              variant="primary"
                              isDisabled={busy || selectedTeam.role === "team-view-only"}
                              onPress={() => void handleAssignSite(site, selectedTeam.id)}
                            >
                              绑定至本团队
                            </Button>
                          )}
                        </div>
                      );
                    })}
                  </div>
                </Card.Content>
              </Card>
            </>
          ) : (
            <Card className="border border-border">
              <Card.Content className="py-10 text-center text-sm text-muted">
                请先在左侧选择或创建一个团队以管理成员角色与站点授权。
              </Card.Content>
            </Card>
          )}
        </div>
      </div>
    </div>
  );
}
