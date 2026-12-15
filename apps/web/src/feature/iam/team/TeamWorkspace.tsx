import {
  Alert,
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
  TextField,
  toast,
} from "@heroui/react";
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
import { copyToClipboard } from "../../../shared/clipboard";
import { ConfirmDialog } from "../../../shared/ConfirmDialog";
import { CopyIcon, PlusIcon } from "../../../shared/icons";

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
  const [error, setError] = useState<string | null>(null);
  const [pendingRemoveMember, setPendingRemoveMember] = useState<TeamMemberDetail | null>(null);
  const [rotateConfirmOpen, setRotateConfirmOpen] = useState(false);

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

  const assignableRoles: { id: TeamRole; label: string }[] = [
    ...(isOwner ? [{ id: "team-owner" as const, label: "所有者" }] : []),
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
      const added = await addTeamMember(token, selectedTeam.id, inviteUsername.trim(), inviteRole);
      setInviteUsername("");
      toast.success(`已将 ${added.username} 添加到团队`);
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
      toast.success(`已将 ${member.username} 调整为「${ROLE_LABELS[nextRole]}」`);
      await loadMembers(selectedTeam.id);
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
      await removeTeamMember(token, selectedTeam.id, target.user_id);
      setPendingRemoveMember(null);
      toast.success(isSelf ? `已退出团队「${selectedTeam.name}」` : `已将 ${target.username} 移出团队`);
      await loadTeams();
      await loadMembers(selectedTeam.id);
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
      await rotateTeamAccessCode(token, selectedTeam.id);
      setRotateConfirmOpen(false);
      toast.success("团队邀请码已重置，旧邀请码已立即失效");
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
      toast.success(targetTeamId ? `已将「${site.Name}」共享给本团队` : `已取消「${site.Name}」的团队共享`);
      await onWebsitesChanged();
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

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-foreground">团队</h1>
          <p className="mt-0.5 text-xs text-muted">管理协作团队、成员权限与共享网站</p>
        </div>
        <div className="flex items-center gap-2">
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
            <Card.Title className="text-sm">我的团队（{teams.length}）</Card.Title>
          </Card.Header>
          <Card.Content className="flex flex-col gap-1 p-2.5">
            {teams.map((t) => {
              const active = t.id === selectedTeamId;
              return (
                <Button
                  key={t.id}
                  fullWidth
                  variant={active ? "secondary" : "ghost"}
                  onPress={() => setSelectedTeamId(t.id)}
                  className="h-auto justify-between gap-2 px-3 py-2.5 text-left"
                >
                  <span className="truncate text-[13.5px] font-medium text-foreground">{t.name}</span>
                  <Chip color={roleChipColor(t.role)} variant="soft" size="sm">
                    <Chip.Label>{ROLE_LABELS[t.role]}</Chip.Label>
                  </Chip>
                </Button>
              );
            })}
            {teams.length === 0 && (
              <EmptyState className="py-12 text-center text-xs text-muted">尚未加入任何团队</EmptyState>
            )}
          </Card.Content>
        </Card>

        <div className="flex flex-col gap-5 lg:col-span-2">
          {selectedTeam ? (
            <>
              <Card>
                <Card.Header className="flex flex-row flex-wrap items-center justify-between gap-3">
                  <div>
                    <Card.Title className="text-base">{selectedTeam.name}</Card.Title>
                    <Card.Description>我的角色：{ROLE_LABELS[selectedTeam.role]}</Card.Description>
                  </div>
                  {selectedTeam.access_code && (
                    <div className="flex flex-wrap items-center gap-2">
                      <Surface variant="secondary" className="rounded-lg px-2.5 py-1 font-mono text-xs text-foreground">
                        {selectedTeam.access_code}
                      </Surface>
                      <Button size="sm" variant="secondary" onPress={() => void copyAccessCode(selectedTeam.access_code!)}>
                        <CopyIcon className="h-3.5 w-3.5" />
                        <span>{copiedCode ? "已复制" : "复制"}</span>
                      </Button>
                      {canManage && (
                        <Button size="sm" variant="secondary" isDisabled={busy} onPress={() => setRotateConfirmOpen(true)}>
                          重置
                        </Button>
                      )}
                    </div>
                  )}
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

                  <Surface variant="default" className="divide-y divide-border/70 rounded-xl ring-1 ring-border/70">
                    {members.map((m) => {
                      const isSelf = m.user_id === currentUserId;
                      const canEdit =
                        isOwner ||
                        (selectedTeam.role === "team-manager" &&
                          (m.role === "team-member" || m.role === "team-view-only"));
                      return (
                        <div key={m.id} className="flex flex-wrap items-center justify-between gap-2 px-4 py-3 text-xs">
                          <div className="flex items-center gap-2.5">
                            <Avatar size="sm" variant="soft" color={m.role === "team-owner" ? "accent" : "default"}>
                              <Avatar.Fallback>{(m.username || "U").slice(0, 1).toUpperCase()}</Avatar.Fallback>
                            </Avatar>
                            <span className="font-medium text-foreground">{m.username || m.user_id.slice(0, 8)}</span>
                            {isSelf && (
                              <Chip size="sm" variant="soft" color="accent">
                                <Chip.Label>当前用户</Chip.Label>
                              </Chip>
                            )}
                            <Chip color={roleChipColor(m.role)} variant="soft" size="sm">
                              <Chip.Label>{ROLE_LABELS[m.role]}</Chip.Label>
                            </Chip>
                          </div>
                          <div className="flex items-center gap-2">
                            {canEdit && !isSelf && (
                              <Select
                                aria-label={`修改 ${m.username} 角色`}
                                variant="secondary"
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
                        </div>
                      );
                    })}
                  </Surface>
                </Card.Content>
              </Card>

              <Card>
                <Card.Header>
                  <Card.Title className="text-sm">团队网站</Card.Title>
                </Card.Header>
                <Card.Content>
                  <Surface variant="default" className="divide-y divide-border/70 rounded-xl ring-1 ring-border/70">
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
                    {websites.length === 0 && (
                      <EmptyState className="py-10 text-center text-xs text-muted">暂无可分配网站</EmptyState>
                    )}
                  </Surface>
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
    </div>
  );
}
