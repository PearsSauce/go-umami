import {
  Alert,
  AlertDialog,
  Avatar,
  Button,
  Card,
  Chip,
  EmptyState,
  Form,
  Input,
  Label,
  ListBox,
  Modal,
  Select,
  Spinner,
  Surface,
  Table,
  TextField,
  ToggleButton,
  ToggleButtonGroup,
  toast,
} from "@heroui/react";
import { type FormEvent, useCallback, useEffect, useMemo, useState } from "react";

import {
  addTeamMember,
  adminAddTeamMember,
  adminDeleteTeam,
  adminListTeamMembers,
  adminListTeamWebsites,
  adminRemoveTeamMember,
  adminRotateTeamAccessCode,
  adminUpdateTeamMemberRole,
  assignWebsiteTeam,
  createTeam,
  deleteMyTeam,
  joinTeamByCode,
  listAdminTeams,
  listMyTeams,
  listTeamMembers,
  listTeamWebsites,
  removeTeamMember,
  rotateTeamAccessCode,
  type SystemRole,
  type TeamAdminView,
  type TeamMemberDetail,
  type TeamMembershipView,
  type TeamRole,
  type TeamWebsiteItem,
  updateTeamMemberRole,
  type WebsiteItem,
} from "../../../shared/apiClient";
import { copyToClipboard } from "../../../shared/clipboard";
import { ConfirmDialog } from "../../../shared/ConfirmDialog";
import { CopyIcon, PlusIcon, TrashIcon } from "../../../shared/icons";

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

interface UnifiedTeamItem {
  id: string;
  name: string;
  accessCode: string;
  myRole?: TeamRole;
  isMember: boolean;
  ownerLabel?: string;
  memberCount?: number;
  websiteCount?: number;
  createdAt: string;
}

export interface TeamWorkspaceProps {
  token: string;
  currentUserId: string;
  currentUserRole: SystemRole;
  websites: WebsiteItem[];
  onWebsitesChanged: () => Promise<void>;
  onOpenWebsite?: (websiteId: string) => void;
}

export function TeamWorkspace({
  token,
  currentUserId,
  currentUserRole,
  websites,
  onWebsitesChanged,
  onOpenWebsite,
}: TeamWorkspaceProps) {
  const isAdmin = currentUserRole === "admin";
  // 方案 1A：平台管理员默认落在「全站团队」视图，可随时切回「我的团队」。
  const [scope, setScope] = useState<"all" | "mine">(() => (isAdmin ? "all" : "mine"));
  const [myTeams, setMyTeams] = useState<TeamMembershipView[]>([]);
  const [adminTeams, setAdminTeams] = useState<TeamAdminView[]>([]);
  const [adminTeamsTotal, setAdminTeamsTotal] = useState<number>(0);

  const [selectedTeamId, setSelectedTeamId] = useState<string>("");
  const [members, setMembers] = useState<TeamMemberDetail[]>([]);
  const [teamSites, setTeamSites] = useState<TeamWebsiteItem[]>([]);
  const [modalMode, setModalMode] = useState<"create" | "join" | null>(null);

  const [teamName, setTeamName] = useState("");
  const [joinCode, setJoinCode] = useState("");
  const [inviteUsername, setInviteUsername] = useState("");
  const [inviteRole, setInviteRole] = useState<TeamRole>("team-member");
  const [copiedCode, setCopiedCode] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [pendingRemoveMember, setPendingRemoveMember] = useState<TeamMemberDetail | null>(null);
  const [rotateConfirmOpen, setRotateConfirmOpen] = useState(false);
  const [dissolveOpen, setDissolveOpen] = useState(false);
  const [dissolveConfirmText, setDissolveConfirmText] = useState("");
  const [dissolveBusy, setDissolveBusy] = useState(false);

  useEffect(() => {
    if (!isAdmin) {
      setScope("mine");
    }
  }, [isAdmin]);

  const loadTeams = useCallback(async () => {
    try {
      const [mineRes, adminRes] = await Promise.all([
        listMyTeams(token),
        isAdmin ? listAdminTeams(token, 100, 0) : Promise.resolve(null),
      ]);
      setMyTeams(mineRes.items);
      if (adminRes) {
        setAdminTeams(adminRes.items);
        setAdminTeamsTotal(adminRes.total);
      } else {
        setAdminTeams([]);
        setAdminTeamsTotal(0);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载团队列表失败");
    }
  }, [token, isAdmin]);

  const displayedTeams = useMemo<UnifiedTeamItem[]>(() => {
    if (isAdmin && scope === "all") {
      return adminTeams.map((t) => ({
        id: t.id,
        name: t.name,
        accessCode: t.access_code || "",
        myRole: t.my_role,
        isMember: t.is_member,
        ownerLabel: t.owner_display_name || t.owner_username || "",
        memberCount: t.member_count,
        websiteCount: t.website_count,
        createdAt: t.created_at,
      }));
    }
    return myTeams.map((t) => ({
      id: t.id,
      name: t.name,
      accessCode: t.access_code || "",
      myRole: t.role,
      isMember: true,
      createdAt: t.created_at,
    }));
  }, [isAdmin, scope, adminTeams, myTeams]);

  useEffect(() => {
    setSelectedTeamId((prev) => {
      if (prev && displayedTeams.some((t) => t.id === prev)) return prev;
      return displayedTeams[0]?.id ?? "";
    });
  }, [displayedTeams]);

  const selectedTeam = displayedTeams.find((t) => t.id === selectedTeamId) ?? null;
  const useAdminApi = Boolean(isAdmin && selectedTeam && (scope === "all" || !selectedTeam.isMember));

  const loadSelectedDetails = useCallback(
    async (teamId: string, asAdmin: boolean) => {
      if (!teamId) {
        setMembers([]);
        setTeamSites([]);
        return;
      }
      try {
        const [mRes, wRes] = await Promise.all([
          asAdmin ? adminListTeamMembers(token, teamId) : listTeamMembers(token, teamId),
          asAdmin ? adminListTeamWebsites(token, teamId) : listTeamWebsites(token, teamId),
        ]);
        setMembers(mRes.items);
        setTeamSites(wRes.items);
      } catch (err) {
        setError(err instanceof Error ? err.message : "加载团队成员与托管站点失败");
      }
    },
    [token],
  );

  useEffect(() => {
    void loadTeams();
  }, [loadTeams]);

  useEffect(() => {
    if (selectedTeamId) {
      void loadSelectedDetails(selectedTeamId, useAdminApi);
    } else {
      setMembers([]);
      setTeamSites([]);
    }
  }, [selectedTeamId, useAdminApi, loadSelectedDetails]);

  const canManage =
    useAdminApi || selectedTeam?.myRole === "team-owner" || selectedTeam?.myRole === "team-manager";
  const isOwnerLevel = useAdminApi || selectedTeam?.myRole === "team-owner";

  const assignableRoles: { id: TeamRole; label: string }[] = [
    ...(isOwnerLevel ? [{ id: "team-owner" as const, label: "所有者" }] : []),
    { id: "team-manager", label: "管理员" },
    { id: "team-member", label: "成员" },
    { id: "team-view-only", label: "只读访客" },
  ];

  const handleCreateTeam = async (e: FormEvent) => {
    e.preventDefault();
    if (!teamName.trim()) return;
    setBusy(true);
    setError(null);
    try {
      const created = await createTeam(token, teamName.trim());
      setTeamName("");
      setModalMode(null);
      toast.success(`已创建团队「${created.name}」`);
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
    try {
      const joined = await joinTeamByCode(token, joinCode.trim());
      setJoinCode("");
      setModalMode(null);
      toast.success(`已加入团队「${joined.name}」`);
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
    try {
      const added = useAdminApi
        ? await adminAddTeamMember(token, selectedTeam.id, inviteUsername.trim(), inviteRole)
        : await addTeamMember(token, selectedTeam.id, inviteUsername.trim(), inviteRole);
      setInviteUsername("");
      toast.success(`已将 ${added.username} 添加到团队`);
      await loadTeams();
      await loadSelectedDetails(selectedTeam.id, useAdminApi);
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
      if (useAdminApi) {
        await adminUpdateTeamMemberRole(token, selectedTeam.id, member.user_id, nextRole);
      } else {
        await updateTeamMemberRole(token, selectedTeam.id, member.user_id, nextRole);
      }
      toast.success(`已将 ${member.username} 调整为「${ROLE_LABELS[nextRole]}」`);
      await loadTeams();
      await loadSelectedDetails(selectedTeam.id, useAdminApi);
    } catch (err) {
      setError(err instanceof Error ? err.message : "更新成员角色失败");
    } finally {
      setBusy(false);
    }
  };

  const confirmRemoveMember = async () => {
    if (!selectedTeam || !pendingRemoveMember) return;
    const target = pendingRemoveMember;
    const isSelf = target.user_id === currentUserId;
    setBusy(true);
    setError(null);
    try {
      if (useAdminApi) {
        await adminRemoveTeamMember(token, selectedTeam.id, target.user_id);
      } else {
        await removeTeamMember(token, selectedTeam.id, target.user_id);
      }
      setPendingRemoveMember(null);
      toast.success(isSelf ? `已退出团队「${selectedTeam.name}」` : `已将 ${target.username} 移出团队`);
      await loadTeams();
      await loadSelectedDetails(selectedTeam.id, useAdminApi);
      await onWebsitesChanged();
    } catch (err) {
      setError(err instanceof Error ? err.message : "移出成员失败");
    } finally {
      setBusy(false);
    }
  };

  const confirmRotateCode = async () => {
    if (!selectedTeam) return;
    setBusy(true);
    setError(null);
    try {
      if (useAdminApi) {
        await adminRotateTeamAccessCode(token, selectedTeam.id);
      } else {
        await rotateTeamAccessCode(token, selectedTeam.id);
      }
      setRotateConfirmOpen(false);
      toast.success("团队邀请码已重置，旧邀请码已立即失效");
      await loadTeams();
    } catch (err) {
      setError(err instanceof Error ? err.message : "重置邀请码失败");
    } finally {
      setBusy(false);
    }
  };

  const handleConfirmDissolveTeam = async () => {
    if (!selectedTeam || dissolveConfirmText.trim() !== selectedTeam.name) return;
    setDissolveBusy(true);
    setError(null);
    try {
      const res = useAdminApi
        ? await adminDeleteTeam(token, selectedTeam.id)
        : await deleteMyTeam(token, selectedTeam.id);
      const removedName = selectedTeam.name;
      setDissolveOpen(false);
      setDissolveConfirmText("");
      setSelectedTeamId("");
      toast.success(`已解散团队「${removedName}」`, {
        description:
          res.detached_websites > 0
            ? `${res.detached_websites} 个团队站点已安全回退至各自创建者个人名下，历史统计未丢失。`
            : "团队与成员关系已清理完成。",
      });
      await loadTeams();
      await onWebsitesChanged();
    } catch (err) {
      setError(err instanceof Error ? err.message : "解散团队失败");
    } finally {
      setDissolveBusy(false);
    }
  };

  const handleAssignSite = async (site: WebsiteItem, targetTeamId: string | null) => {
    setBusy(true);
    setError(null);
    try {
      await assignWebsiteTeam(token, site.ID, targetTeamId);
      toast.success(targetTeamId ? `已将「${site.Name}」共享给本团队` : `已取消「${site.Name}」的团队共享`);
      await onWebsitesChanged();
      await loadTeams();
      if (selectedTeam) {
        await loadSelectedDetails(selectedTeam.id, useAdminApi);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : "变更站点归属失败");
    } finally {
      setBusy(false);
    }
  };

  const copyAccessCode = async (code: string) => {
    const ok = await copyToClipboard(code, "团队邀请码已复制");
    if (ok) {
      setCopiedCode(true);
      window.setTimeout(() => setCopiedCode(false), 1800);
    }
  };

  const myBindableWebsites = useMemo(
    () => (selectedTeam && selectedTeam.isMember ? websites : []),
    [selectedTeam, websites],
  );

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-foreground">团队</h1>
          <p className="mt-0.5 text-xs text-muted">
            {isAdmin && scope === "all"
              ? "全站团队台账：查看所有团队所有者、成员与托管站点，支持跨团队代管治理与安全解散"
              : "管理协作团队、成员权限与共享网站"}
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {isAdmin && (
            <ToggleButtonGroup
              size="sm"
              selectionMode="single"
              disallowEmptySelection
              aria-label="团队视角切换"
              selectedKeys={new Set([scope])}
              onSelectionChange={(keys) => {
                const next = [...keys][0];
                if (next === "all" || next === "mine") {
                  setScope(next);
                }
              }}
            >
              <ToggleButton id="all">全站团队（{adminTeamsTotal || adminTeams.length}）</ToggleButton>
              <ToggleButton id="mine">我的团队（{myTeams.length}）</ToggleButton>
            </ToggleButtonGroup>
          )}
          <Button
            size="sm"
            variant="secondary"
            onPress={() => {
              setError(null);
              setModalMode("join");
            }}
          >
            加入团队
          </Button>
          <Button
            size="sm"
            variant="primary"
            onPress={() => {
              setError(null);
              setModalMode("create");
            }}
            className="h-9 px-3.5"
          >
            <PlusIcon className="h-4 w-4" />
            <span>创建团队</span>
          </Button>
        </div>
      </div>

      {error && (
        <Alert status="danger">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Description>{error}</Alert.Description>
          </Alert.Content>
        </Alert>
      )}

      <div className="grid grid-cols-1 items-start gap-5 lg:grid-cols-3">
        <Card className="overflow-hidden p-0">
          <Card.Header className="border-b border-border/70 px-4 py-3.5">
            <Card.Title className="text-sm">
              {isAdmin && scope === "all"
                ? `全站团队（${adminTeamsTotal || displayedTeams.length}）`
                : `我的团队（${displayedTeams.length}）`}
            </Card.Title>
          </Card.Header>
          <Card.Content className="flex flex-col gap-1 p-2.5">
            {displayedTeams.map((t) => {
              const active = t.id === selectedTeamId;
              return (
                <Button
                  key={t.id}
                  fullWidth
                  variant={active ? "secondary" : "ghost"}
                  onPress={() => setSelectedTeamId(t.id)}
                  className="h-auto flex-col items-stretch gap-1 px-3 py-2.5 text-left"
                >
                  <div className="flex items-center justify-between gap-2">
                    <span className="truncate text-[13.5px] font-medium text-foreground">{t.name}</span>
                    {t.myRole ? (
                      <Chip color={roleChipColor(t.myRole)} variant="soft" size="sm" className="shrink-0">
                        <Chip.Label>{ROLE_LABELS[t.myRole]}</Chip.Label>
                      </Chip>
                    ) : (
                      <Chip color="default" variant="soft" size="sm" className="shrink-0">
                        <Chip.Label>平台治理</Chip.Label>
                      </Chip>
                    )}
                  </div>
                  {isAdmin && scope === "all" && (
                    <div className="flex items-center justify-between text-[11px] font-normal text-muted tabular-nums">
                      <span className="truncate">所有者：{t.ownerLabel || "—"}</span>
                      <span className="shrink-0">
                        {t.memberCount ?? 0} 成员 · {t.websiteCount ?? 0} 站点
                      </span>
                    </div>
                  )}
                </Button>
              );
            })}
            {displayedTeams.length === 0 && (
              <EmptyState className="py-12 text-center text-xs text-muted">
                {isAdmin && scope === "all" ? "当前平台尚无任何协作团队" : "尚未加入任何团队"}
              </EmptyState>
            )}
          </Card.Content>
        </Card>

        <div className="flex flex-col gap-5 lg:col-span-2">
          {selectedTeam ? (
            <>
              <Card>
                <Card.Header className="flex flex-row flex-wrap items-center justify-between gap-3">
                  <div>
                    <div className="flex flex-wrap items-center gap-2">
                      <Card.Title className="text-base">{selectedTeam.name}</Card.Title>
                      {useAdminApi && !selectedTeam.isMember && (
                        <Chip size="sm" variant="soft" color="accent">
                          <Chip.Label>平台管理视角</Chip.Label>
                        </Chip>
                      )}
                    </div>
                    <Card.Description>
                      {selectedTeam.myRole
                        ? `我的角色：${ROLE_LABELS[selectedTeam.myRole]}`
                        : `所有者：${selectedTeam.ownerLabel || "—"} · ${members.length} 名成员`}
                    </Card.Description>
                  </div>
                  <div className="flex flex-wrap items-center gap-2">
                    {selectedTeam.accessCode && (
                      <>
                        <Surface variant="secondary" className="rounded-lg px-2.5 py-1 font-mono text-xs text-foreground">
                          {selectedTeam.accessCode}
                        </Surface>
                        <Button size="sm" variant="secondary" onPress={() => void copyAccessCode(selectedTeam.accessCode)}>
                          <CopyIcon className="h-3.5 w-3.5" />
                          <span>{copiedCode ? "已复制" : "复制"}</span>
                        </Button>
                        {canManage && (
                          <Button size="sm" variant="secondary" isDisabled={busy} onPress={() => setRotateConfirmOpen(true)}>
                            重置
                          </Button>
                        )}
                      </>
                    )}
                    {isOwnerLevel && (
                      <Button
                        size="sm"
                        variant="danger-soft"
                        isDisabled={busy}
                        onPress={() => {
                          setDissolveConfirmText("");
                          setDissolveOpen(true);
                        }}
                      >
                        <TrashIcon className="h-3.5 w-3.5" />
                        <span>解散团队</span>
                      </Button>
                    )}
                  </div>
                </Card.Header>

                <Card.Content className="flex flex-col gap-4">
                  {canManage && (
                    <Surface variant="secondary" className="flex flex-wrap items-center gap-2 rounded-xl p-3">
                      <TextField
                        aria-label="成员用户名"
                        variant="primary"
                        value={inviteUsername}
                        onChange={setInviteUsername}
                        className="min-w-[160px] flex-1"
                      >
                        <Input placeholder="输入用户名添加成员" />
                      </TextField>

                      <Select
                        aria-label="选择角色"
                        variant="primary"
                        value={inviteRole}
                        onChange={(k) => k != null && setInviteRole(String(k) as TeamRole)}
                        className="w-32"
                      >
                        <Select.Trigger>
                          <Select.Value />
                          <Select.Indicator />
                        </Select.Trigger>
                        <Select.Popover>
                          <ListBox>
                            {assignableRoles.map((r) => (
                              <ListBox.Item key={r.id} id={r.id} textValue={r.label}>
                                {r.label}
                                <ListBox.ItemIndicator />
                              </ListBox.Item>
                            ))}
                          </ListBox>
                        </Select.Popover>
                      </Select>

                      <Button size="sm" variant="primary" isDisabled={busy} onPress={() => void handleInviteMember()}>
                        {busy && <Spinner size="sm" color="current" />}
                        <span>添加成员</span>
                      </Button>
                    </Surface>
                  )}

                  {members.length === 0 ? (
                    <Surface variant="secondary" className="rounded-xl">
                      <EmptyState className="py-8 text-center text-xs text-muted">暂无成员记录</EmptyState>
                    </Surface>
                  ) : (
                    <Table variant="secondary">
                      <Table.ScrollContainer>
                        <Table.Content aria-label="团队成员列表">
                          <Table.Header>
                            <Table.Column isRowHeader>成员</Table.Column>
                            <Table.Column className="whitespace-nowrap">角色</Table.Column>
                            <Table.Column className="whitespace-nowrap text-right">操作</Table.Column>
                          </Table.Header>
                          <Table.Body>
                            {members.map((m) => {
                              const isSelf = m.user_id === currentUserId;
                              const canEdit =
                                isOwnerLevel ||
                                (selectedTeam.myRole === "team-manager" &&
                                  (m.role === "team-member" || m.role === "team-view-only"));
                              return (
                                <Table.Row key={m.id} id={m.id}>
                                  <Table.Cell>
                                    <div className="flex items-center gap-2.5 text-xs">
                                      <Avatar size="sm" variant="soft" color={m.role === "team-owner" ? "accent" : "default"}>
                                        <Avatar.Fallback>{(m.display_name || m.username || "U").slice(0, 1).toUpperCase()}</Avatar.Fallback>
                                      </Avatar>
                                      <div className="min-w-0">
                                        <div className="flex flex-wrap items-center gap-1.5">
                                          <span className="truncate font-medium text-foreground">
                                            {m.display_name || m.username || m.user_id.slice(0, 8)}
                                          </span>
                                          {m.display_name && m.username && m.display_name !== m.username ? (
                                            <span className="font-normal text-muted">@{m.username}</span>
                                          ) : null}
                                          {isSelf && (
                                            <Chip size="sm" variant="soft" color="accent">
                                              <Chip.Label>当前用户</Chip.Label>
                                            </Chip>
                                          )}
                                        </div>
                                        {m.email && <div className="truncate text-[11px] text-muted">{m.email}</div>}
                                      </div>
                                    </div>
                                  </Table.Cell>
                                  <Table.Cell className="whitespace-nowrap">
                                    <Chip color={roleChipColor(m.role)} variant="soft" size="sm">
                                      <Chip.Label>{ROLE_LABELS[m.role]}</Chip.Label>
                                    </Chip>
                                  </Table.Cell>
                                  <Table.Cell className="whitespace-nowrap text-right">
                                    <div className="inline-flex items-center justify-end gap-2">
                                      {canEdit && (!isSelf || useAdminApi) && (
                                        <Select
                                          aria-label={`修改 ${m.username} 角色`}
                                          variant="primary"
                                          value={m.role}
                                          onChange={(k) => k != null && void handleRoleChange(m, String(k) as TeamRole)}
                                          className="w-28"
                                        >
                                          <Select.Trigger>
                                            <Select.Value />
                                            <Select.Indicator />
                                          </Select.Trigger>
                                          <Select.Popover>
                                            <ListBox>
                                              {assignableRoles.map((r) => (
                                                <ListBox.Item key={r.id} id={r.id} textValue={r.label}>
                                                  {r.label}
                                                  <ListBox.ItemIndicator />
                                                </ListBox.Item>
                                              ))}
                                            </ListBox>
                                          </Select.Popover>
                                        </Select>
                                      )}
                                      {(canEdit || isSelf) && (
                                        <Button
                                          size="sm"
                                          variant="danger-soft"
                                          isDisabled={busy}
                                          onPress={() => setPendingRemoveMember(m)}
                                        >
                                          {isSelf ? "退出" : "移出"}
                                        </Button>
                                      )}
                                    </div>
                                  </Table.Cell>
                                </Table.Row>
                              );
                            })}
                          </Table.Body>
                        </Table.Content>
                      </Table.ScrollContainer>
                    </Table>
                  )}
                </Card.Content>
              </Card>

              <Card>
                <Card.Header className="flex flex-row items-center justify-between gap-2">
                  <Card.Title className="text-sm">团队托管站点（{teamSites.length}）</Card.Title>
                </Card.Header>
                <Card.Content className="flex flex-col gap-3">
                  {teamSites.length === 0 ? (
                    <Surface variant="secondary" className="rounded-xl">
                      <EmptyState className="py-8 text-center text-xs text-muted">该团队暂未绑定任何托管站点</EmptyState>
                    </Surface>
                  ) : (
                    <Table variant="secondary">
                      <Table.ScrollContainer>
                        <Table.Content aria-label="团队托管站点列表">
                          <Table.Header>
                            <Table.Column isRowHeader>站点与域名</Table.Column>
                            <Table.Column className="whitespace-nowrap">创建者</Table.Column>
                            <Table.Column className="whitespace-nowrap text-right">操作</Table.Column>
                          </Table.Header>
                          <Table.Body>
                            {teamSites.map((site) => (
                              <Table.Row key={site.id} id={site.id}>
                                <Table.Cell>
                                  <div className="min-w-0 text-xs">
                                    <div className="flex items-center gap-2">
                                      <span className="truncate font-medium text-foreground">{site.name}</span>
                                      {site.share_id && (
                                        <Chip size="sm" variant="soft" color="success">
                                          <Chip.Label>已分享</Chip.Label>
                                        </Chip>
                                      )}
                                    </div>
                                    <div className="truncate text-[11px] text-muted">{site.domain}</div>
                                  </div>
                                </Table.Cell>
                                <Table.Cell className="whitespace-nowrap text-xs text-muted">
                                  {site.owner_display_name || site.owner_username || "—"}
                                </Table.Cell>
                                <Table.Cell className="whitespace-nowrap text-right">
                                  {onOpenWebsite ? (
                                    <Button size="sm" variant="secondary" onPress={() => onOpenWebsite(site.id)}>
                                      查看报表
                                    </Button>
                                  ) : (
                                    <span className="text-xs text-muted">—</span>
                                  )}
                                </Table.Cell>
                              </Table.Row>
                            ))}
                          </Table.Body>
                        </Table.Content>
                      </Table.ScrollContainer>
                    </Table>
                  )}

                  {selectedTeam.isMember && myBindableWebsites.length > 0 && (
                    <div className="flex flex-col gap-2 pt-1">
                      <div className="text-xs font-medium text-muted">将我的站点移入或移出本团队</div>
                      <Table variant="secondary">
                        <Table.ScrollContainer>
                          <Table.Content aria-label="我的可绑定站点列表">
                            <Table.Header>
                              <Table.Column isRowHeader>站点</Table.Column>
                              <Table.Column>域名</Table.Column>
                              <Table.Column className="whitespace-nowrap text-right">归属操作</Table.Column>
                            </Table.Header>
                            <Table.Body>
                              {myBindableWebsites.map((site) => {
                                const bound = site.TeamID === selectedTeam.id;
                                return (
                                  <Table.Row key={site.ID} id={site.ID}>
                                    <Table.Cell className="text-xs font-medium text-foreground">{site.Name}</Table.Cell>
                                    <Table.Cell className="font-mono text-xs text-muted">{site.Domain}</Table.Cell>
                                    <Table.Cell className="whitespace-nowrap text-right">
                                      {bound ? (
                                        <Button
                                          size="sm"
                                          variant="secondary"
                                          isDisabled={busy || selectedTeam.myRole === "team-view-only"}
                                          onPress={() => void handleAssignSite(site, null)}
                                        >
                                          取消团队共享
                                        </Button>
                                      ) : (
                                        <Button
                                          size="sm"
                                          variant="primary"
                                          isDisabled={busy || selectedTeam.myRole === "team-view-only"}
                                          onPress={() => void handleAssignSite(site, selectedTeam.id)}
                                        >
                                          移入本团队
                                        </Button>
                                      )}
                                    </Table.Cell>
                                  </Table.Row>
                                );
                              })}
                            </Table.Body>
                          </Table.Content>
                        </Table.ScrollContainer>
                      </Table>
                    </div>
                  )}
                </Card.Content>
              </Card>
            </>
          ) : (
            <Card>
              <Card.Content>
                <EmptyState className="py-16 text-center text-xs text-muted">
                  创建团队或输入邀请码加入团队后，可在此管理成员角色与共享网站。
                </EmptyState>
              </Card.Content>
            </Card>
          )}
        </div>
      </div>

      <Modal.Backdrop
        isOpen={Boolean(modalMode)}
        onOpenChange={(open) => {
          if (!open) setModalMode(null);
        }}
      >
        <Modal.Container size="md">
          <Modal.Dialog>
            <Modal.CloseTrigger />
            {modalMode === "create" ? (
              <>
                <Modal.Header>
                  <Modal.Heading>创建团队</Modal.Heading>
                </Modal.Header>
                <Form onSubmit={(e) => void handleCreateTeam(e)}>
                  <Modal.Body className="flex flex-col gap-4">
                    <TextField fullWidth variant="secondary" value={teamName} onChange={setTeamName} isRequired>
                      <Label>团队名称</Label>
                      <Input placeholder="例如：增长产品组" />
                    </TextField>
                  </Modal.Body>
                  <Modal.Footer>
                    <Button type="button" size="sm" variant="secondary" onPress={() => setModalMode(null)}>
                      取消
                    </Button>
                    <Button type="submit" size="sm" variant="primary" isDisabled={busy}>
                      {busy && <Spinner size="sm" color="current" />}
                      <span>创建</span>
                    </Button>
                  </Modal.Footer>
                </Form>
              </>
            ) : modalMode === "join" ? (
              <>
                <Modal.Header>
                  <Modal.Heading>加入团队</Modal.Heading>
                </Modal.Header>
                <Form onSubmit={(e) => void handleJoinByCode(e)}>
                  <Modal.Body className="flex flex-col gap-4">
                    <TextField fullWidth variant="secondary" value={joinCode} onChange={setJoinCode} isRequired>
                      <Label>团队邀请码</Label>
                      <Input placeholder="输入 16 位邀请码" className="font-mono" />
                    </TextField>
                  </Modal.Body>
                  <Modal.Footer>
                    <Button type="button" size="sm" variant="secondary" onPress={() => setModalMode(null)}>
                      取消
                    </Button>
                    <Button type="submit" size="sm" variant="primary" isDisabled={busy}>
                      {busy && <Spinner size="sm" color="current" />}
                      <span>加入</span>
                    </Button>
                  </Modal.Footer>
                </Form>
              </>
            ) : null}
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>

      <ConfirmDialog
        isOpen={Boolean(pendingRemoveMember)}
        title={pendingRemoveMember?.user_id === currentUserId ? "确认退出团队" : "确认移出团队成员"}
        description={
          pendingRemoveMember && selectedTeam
            ? pendingRemoveMember.user_id === currentUserId
              ? `确定要退出团队「${selectedTeam.name}」吗？退出后将失去该团队下共享网站的访问权限。`
              : `确定要将成员「${pendingRemoveMember.username}」移出团队「${selectedTeam.name}」吗？`
            : ""
        }
        confirmLabel={pendingRemoveMember?.user_id === currentUserId ? "确认退出" : "确认移出"}
        isPending={busy}
        onConfirm={confirmRemoveMember}
        onClose={() => setPendingRemoveMember(null)}
      />

      <ConfirmDialog
        isOpen={rotateConfirmOpen}
        title="确认重置团队邀请码"
        description={
          selectedTeam
            ? `重置后，团队「${selectedTeam.name}」原有的邀请码将立即失效，新成员需使用新邀请码加入。`
            : ""
        }
        confirmLabel="确认重置"
        status="warning"
        confirmVariant="primary"
        isPending={busy}
        onConfirm={confirmRotateCode}
        onClose={() => setRotateConfirmOpen(false)}
      />

      <AlertDialog.Backdrop
        isOpen={dissolveOpen}
        onOpenChange={(open) => {
          if (!open && !dissolveBusy) setDissolveOpen(false);
        }}
        isDismissable={!dissolveBusy}
        isKeyboardDismissDisabled={dissolveBusy}
      >
        <AlertDialog.Container size="sm">
          <AlertDialog.Dialog>
            <AlertDialog.Header>
              <AlertDialog.Icon status="danger" />
              <AlertDialog.Heading>确认解散团队</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body className="flex flex-col gap-3">
              <p className="text-xs leading-relaxed text-muted">
                即将永久解散团队 <strong className="text-foreground">{selectedTeam?.name}</strong> 并移除全部成员关系。
                该团队下托管的 <strong className="text-foreground">{teamSites.length}</strong> 个站点会自动回退至各自创建者个人名下，历史统计数据不会被删除。请输入完整团队名称以确认操作。
              </p>
              <TextField
                fullWidth
                variant="secondary"
                value={dissolveConfirmText}
                onChange={setDissolveConfirmText}
                isDisabled={dissolveBusy}
              >
                <Label>输入团队名称：{selectedTeam?.name}</Label>
                <Input placeholder={selectedTeam?.name} />
              </TextField>
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button size="sm" variant="tertiary" isDisabled={dissolveBusy} onPress={() => setDissolveOpen(false)}>
                取消
              </Button>
              <Button
                size="sm"
                variant="danger"
                isDisabled={dissolveBusy || !selectedTeam || dissolveConfirmText.trim() !== selectedTeam.name}
                onPress={() => void handleConfirmDissolveTeam()}
              >
                {dissolveBusy && <Spinner size="sm" color="current" />}
                <span>{dissolveBusy ? "解散中..." : "确认解散"}</span>
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    </div>
  );
}
