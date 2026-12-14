import { Button, Chip } from "@heroui/react";
import { type FormEvent, useCallback, useEffect, useState } from "react";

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
import { CloseIcon, CopyIcon, PlusIcon } from "../../../shared/icons";

const ROLE_LABELS: Record<TeamRole, string> = {
  "team-owner": "所有者",
  "team-manager": "管理员",
  "team-member": "成员",
  "team-view-only": "只读访客",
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
  const [modalMode, setModalMode] = useState<"create" | "join" | null>(null);

  const [teamName, setTeamName] = useState("");
  const [joinCode, setJoinCode] = useState("");
  const [inviteUsername, setInviteUsername] = useState("");
  const [inviteRole, setInviteRole] = useState<TeamRole>("team-member");
  const [copiedCode, setCopiedCode] = useState(false);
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

  const handleCreateTeam = async (e: FormEvent) => {
    e.preventDefault();
    if (!teamName.trim()) return;
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      const created = await createTeam(token, teamName.trim());
      setTeamName("");
      setModalMode(null);
      setNotice(`已创建团队「${created.name}」。`);
      await loadTeams();
      setSelectedTeamId(created.id);
    } catch (err) {
      setError(err instanceof Error ? err.message : "创建团队失败");
    } finally {
      setBusy(false);
    }
  };

  const handleJoinByCode = async (e: FormEvent) => {
    e.preventDefault();
    if (!joinCode.trim()) return;
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      const joined = await joinTeamByCode(token, joinCode.trim());
      setJoinCode("");
      setModalMode(null);
      setNotice(`已加入团队「${joined.name}」。`);
      await loadTeams();
      setSelectedTeamId(joined.id);
      await onWebsitesChanged();
    } catch (err) {
      setError(err instanceof Error ? err.message : "加入团队失败");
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
      setInviteUsername("");
      setNotice(`已将 ${added.username} 添加到团队。`);
      await loadMembers(selectedTeam.id);
    } catch (err) {
      setError(err instanceof Error ? err.message : "添加成员失败");
    } finally {
      setBusy(false);
    }
  };

  const handleRoleChange = async (member: TeamMemberDetail, nextRole: TeamRole) => {
    if (!selectedTeam || member.role === nextRole) return;
    setBusy(true);
    setError(null);
    try {
      await updateTeamMemberRole(token, selectedTeam.id, member.user_id, nextRole);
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
    try {
      await removeTeamMember(token, selectedTeam.id, member.user_id);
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
    try {
      await rotateTeamAccessCode(token, selectedTeam.id);
      setNotice("团队邀请码已重置。");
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
    try {
      await assignWebsiteTeam(token, site.ID, targetTeamId);
      await onWebsitesChanged();
    } catch (err) {
      setError(err instanceof Error ? err.message : "变更站点归属失败");
    } finally {
      setBusy(false);
    }
  };

  const copyAccessCode = async (code: string) => {
    try {
      await navigator.clipboard.writeText(code);
      setCopiedCode(true);
      window.setTimeout(() => setCopiedCode(false), 1800);
    } catch {
      // 忽略剪贴板异常。
    }
  };

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-foreground">团队</h1>
          <p className="mt-0.5 text-xs text-muted">管理协作团队、成员权限与共享网站</p>
        </div>
        <div className="flex items-center gap-2">
          <Button size="sm" variant="secondary" onPress={() => { setError(null); setModalMode("join"); }}>
            加入团队
          </Button>
          <Button size="sm" variant="primary" onPress={() => { setError(null); setModalMode("create"); }} className="h-9 px-3.5">
            <PlusIcon className="h-4 w-4" />
            <span>创建团队</span>
          </Button>
        </div>
      </div>

      {notice && (
        <div className="rounded-xl border border-accent/35 bg-accent/10 px-4 py-2.5 text-xs text-foreground">
          {notice}
        </div>
      )}
      {error && (
        <div className="rounded-xl border border-danger/35 bg-danger/10 px-4 py-2.5 text-xs text-danger">{error}</div>
      )}

      <div className="grid grid-cols-1 gap-5 lg:grid-cols-3">
        <div className="umami-card flex flex-col overflow-hidden">
          <div className="border-b border-border px-4 py-3.5 text-sm font-semibold text-foreground">
            我的团队（{teams.length}）
          </div>
          <div className="flex flex-col gap-1 p-2.5">
            {teams.map((t) => {
              const active = t.id === selectedTeamId;
              return (
                <button
                  key={t.id}
                  type="button"
                  onClick={() => setSelectedTeamId(t.id)}
                  className={`flex cursor-pointer items-center justify-between gap-2 rounded-lg px-3 py-2.5 text-left ${
                    active ? "bg-[var(--umami-sidebar-active)]" : "hover:bg-surface-secondary/70"
                  }`}
                >
                  <span className="truncate text-[13.5px] font-medium text-foreground">{t.name}</span>
                  <Chip color={roleChipColor(t.role)} variant="soft" size="sm">
                    <Chip.Label>{ROLE_LABELS[t.role]}</Chip.Label>
                  </Chip>
                </button>
              );
            })}
            {teams.length === 0 && (
              <div className="py-12 text-center text-xs text-muted">尚未加入任何团队</div>
            )}
          </div>
        </div>

        <div className="flex flex-col gap-5 lg:col-span-2">
          {selectedTeam ? (
            <>
              {/* 成员与邀请码 */}
              <section className="umami-card flex flex-col gap-4 p-5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div>
                    <h2 className="text-base font-semibold text-foreground">{selectedTeam.name}</h2>
                    <p className="mt-0.5 text-xs text-muted">我的角色：{ROLE_LABELS[selectedTeam.role]}</p>
                  </div>
                  {selectedTeam.access_code && (
                    <div className="flex items-center gap-2">
                      <code className="rounded-md border border-border bg-surface-secondary px-2.5 py-1 font-mono text-xs text-foreground">
                        {selectedTeam.access_code}
                      </code>
                      <Button size="sm" variant="secondary" onPress={() => void copyAccessCode(selectedTeam.access_code!)}>
                        <CopyIcon className="h-3.5 w-3.5" />
                        <span>{copiedCode ? "已复制" : "复制"}</span>
                      </Button>
                      {canManage && (
                        <Button size="sm" variant="secondary" isDisabled={busy} onPress={() => void handleRotateCode()}>
                          重置
                        </Button>
                      )}
                    </div>
                  )}
                </div>

                {canManage && (
                  <div className="flex flex-wrap items-center gap-2 rounded-lg border border-border bg-surface-secondary/60 p-3">
                    <input
                      aria-label="成员用户名"
                      placeholder="输入用户名添加成员"
                      value={inviteUsername}
                      onChange={(e) => setInviteUsername(e.target.value)}
                      className="umami-input min-w-0 flex-1"
                    />
                    <select
                      aria-label="选择角色"
                      value={inviteRole}
                      onChange={(e) => setInviteRole(e.target.value as TeamRole)}
                      className="umami-select"
                    >
                      {isOwner && <option value="team-owner">所有者</option>}
                      <option value="team-manager">管理员</option>
                      <option value="team-member">成员</option>
                      <option value="team-view-only">只读访客</option>
                    </select>
                    <Button size="sm" variant="primary" isDisabled={busy} onPress={() => void handleInviteMember()}>
                      添加成员
                    </Button>
                  </div>
                )}

                <div className="divide-y divide-border/70 rounded-lg border border-border">
                  {members.map((m) => {
                    const isSelf = m.user_id === currentUserId;
                    const canEdit =
                      isOwner ||
                      (selectedTeam.role === "team-manager" &&
                        (m.role === "team-member" || m.role === "team-view-only"));
                    return (
                      <div key={m.id} className="flex flex-wrap items-center justify-between gap-2 px-4 py-3 text-xs">
                        <div className="flex items-center gap-2">
                          <span className="font-medium text-foreground">{m.username || m.user_id.slice(0, 8)}</span>
                          {isSelf && <span className="text-[11px] text-muted">(当前用户)</span>}
                          <Chip color={roleChipColor(m.role)} variant="soft" size="sm">
                            <Chip.Label>{ROLE_LABELS[m.role]}</Chip.Label>
                          </Chip>
                        </div>
                        <div className="flex items-center gap-2">
                          {canEdit && !isSelf && (
                            <select
                              aria-label={`修改 ${m.username} 角色`}
                              value={m.role}
                              onChange={(e) => void handleRoleChange(m, e.target.value as TeamRole)}
                              className="umami-select h-7 text-xs"
                            >
                              {isOwner && <option value="team-owner">所有者</option>}
                              <option value="team-manager">管理员</option>
                              <option value="team-member">成员</option>
                              <option value="team-view-only">只读访客</option>
                            </select>
                          )}
                          {(canEdit || isSelf) && (
                            <Button size="sm" variant="tertiary" isDisabled={busy} onPress={() => void handleRemoveMember(m)}>
                              {isSelf ? "退出" : "移出"}
                            </Button>
                          )}
                        </div>
                      </div>
                    );
                  })}
                </div>
              </section>

              {/* 团队共享网站 */}
              <section className="umami-card flex flex-col gap-3 p-5">
                <h3 className="text-sm font-semibold text-foreground">团队网站</h3>
                <div className="divide-y divide-border/70 rounded-lg border border-border">
                  {websites.map((site) => {
                    const bound = site.TeamID === selectedTeam.id;
                    return (
                      <div key={site.ID} className="flex flex-wrap items-center justify-between gap-2 px-4 py-3 text-xs">
                        <div>
                          <div className="font-medium text-foreground">{site.Name}</div>
                          <div className="text-muted">{site.Domain}</div>
                        </div>
                        {bound ? (
                          <Button
                            size="sm"
                            variant="secondary"
                            isDisabled={busy || selectedTeam.role === "team-view-only"}
                            onPress={() => void handleAssignSite(site, null)}
                          >
                            取消团队共享
                          </Button>
                        ) : (
                          <Button
                            size="sm"
                            variant="primary"
                            isDisabled={busy || selectedTeam.role === "team-view-only"}
                            onPress={() => void handleAssignSite(site, selectedTeam.id)}
                          >
                            移入本团队
                          </Button>
                        )}
                      </div>
                    );
                  })}
                </div>
              </section>
            </>
          ) : (
            <div className="umami-card py-16 text-center text-xs text-muted">
              创建团队或输入邀请码加入团队后，可在此管理成员角色与共享网站。
            </div>
          )}
        </div>
      </div>

      {/* 创建 / 加入弹窗 */}
      {modalMode && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/45 p-4">
          <div className="umami-card w-full max-w-md p-6 shadow-xl">
            <div className="mb-4 flex items-center justify-between">
              <h2 className="text-base font-semibold text-foreground">
                {modalMode === "create" ? "创建团队" : "加入团队"}
              </h2>
              <button
                type="button"
                aria-label="关闭弹窗"
                onClick={() => setModalMode(null)}
                className="cursor-pointer rounded-md p-1 text-muted hover:bg-surface-secondary hover:text-foreground"
              >
                <CloseIcon className="h-4 w-4" />
              </button>
            </div>
            {modalMode === "create" ? (
              <form onSubmit={(e) => void handleCreateTeam(e)} className="flex flex-col gap-4">
                <div className="flex flex-col gap-1.5">
                  <label className="text-xs font-medium text-foreground">团队名称</label>
                  <input
                    required
                    value={teamName}
                    onChange={(e) => setTeamName(e.target.value)}
                    placeholder="例如：增长产品组"
                    className="umami-input w-full"
                  />
                </div>
                <div className="flex justify-end gap-2">
                  <Button type="button" size="sm" variant="secondary" onPress={() => setModalMode(null)}>
                    取消
                  </Button>
                  <Button type="submit" size="sm" variant="primary" isDisabled={busy}>
                    创建
                  </Button>
                </div>
              </form>
            ) : (
              <form onSubmit={(e) => void handleJoinByCode(e)} className="flex flex-col gap-4">
                <div className="flex flex-col gap-1.5">
                  <label className="text-xs font-medium text-foreground">团队邀请码</label>
                  <input
                    required
                    value={joinCode}
                    onChange={(e) => setJoinCode(e.target.value)}
                    placeholder="输入 16 位邀请码"
                    className="umami-input w-full font-mono text-xs"
                  />
                </div>
                <div className="flex justify-end gap-2">
                  <Button type="button" size="sm" variant="secondary" onPress={() => setModalMode(null)}>
                    取消
                  </Button>
                  <Button type="submit" size="sm" variant="primary" isDisabled={busy}>
                    加入
                  </Button>
                </div>
              </form>
            )}
          </div>
        </div>
      )}
    </div>
  );
}
