import { KPI } from "@heroui-pro/react/kpi";
import { KPIGroup } from "@heroui-pro/react/kpi-group";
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
  Modal,
  SearchField,
  Spinner,
  Surface,
  Switch,
  Table,
  TextField,
  ToggleButton,
  ToggleButtonGroup,
  toast,
} from "@heroui/react";
import { type FormEvent, useCallback, useEffect, useMemo, useState } from "react";

import {
  adminCreateUser,
  adminDeleteUser,
  adminListUsers,
  adminUpdateUser,
  type SystemRole,
  type UserProfile,
} from "../../../shared/apiClient";
import { ConfirmDialog } from "../../../shared/ConfirmDialog";
import { formatDate, formatExactNumber } from "../../../shared/dateRange";
import { PlusIcon, UserShieldIcon } from "../../../shared/icons";
import { TableRowsSkeleton } from "../../../shared/PageSkeletons";

export interface UsersPageProps {
  token: string;
  currentUserId: string;
  currentUserRole: SystemRole;
}

const ROLE_META: Record<SystemRole, { label: string; color: "accent" | "default" | "warning" }> = {
  admin: { label: "管理员", color: "accent" },
  user: { label: "标准成员", color: "default" },
  "view-only": { label: "只读访客", color: "warning" },
};

export function UsersPage({ token, currentUserId, currentUserRole }: UsersPageProps) {
  const [users, setUsers] = useState<UserProfile[]>([]);
  const [total, setTotal] = useState(0);
  const [query, setQuery] = useState("");
  const [debouncedQuery, setDebouncedQuery] = useState("");
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const [createOpen, setCreateOpen] = useState(false);
  const [newUsername, setNewUsername] = useState("");
  const [newPassword, setNewPassword] = useState("");
  const [newRole, setNewRole] = useState<SystemRole>("user");

  const [editingUser, setEditingUser] = useState<UserProfile | null>(null);
  const [editRole, setEditRole] = useState<SystemRole>("user");
  const [editDisabled, setEditDisabled] = useState(false);
  const [resetPassword, setResetPassword] = useState("");
  const [deletingUser, setDeletingUser] = useState<UserProfile | null>(null);

  useEffect(() => {
    const timer = window.setTimeout(() => {
      setDebouncedQuery(query);
    }, 280);
    return () => window.clearTimeout(timer);
  }, [query]);

  const loadUsers = useCallback(
    async (searchText?: string) => {
      if (currentUserRole !== "admin") {
        setLoading(false);
        return;
      }
      setLoading(true);
      setError(null);
      try {
        const res = await adminListUsers(token, { q: searchText ?? debouncedQuery, limit: 100 });
        setUsers(res.items);
        setTotal(res.total);
      } catch (err) {
        setError(err instanceof Error ? err.message : "加载用户列表失败");
      } finally {
        setLoading(false);
      }
    },
    [token, currentUserRole, debouncedQuery],
  );

  useEffect(() => {
    void loadUsers();
  }, [loadUsers]);

  const stats = useMemo(() => {
    let admins = 0;
    let disabled = 0;
    for (const u of users) {
      if (u.role === "admin" && !u.disabled) admins++;
      if (u.disabled) disabled++;
    }
    return { total, admins, disabled };
  }, [users, total]);

  const handleCreate = async (e: FormEvent) => {
    e.preventDefault();
    if (!newUsername.trim() || !newPassword) return;
    setBusy(true);
    setError(null);
    try {
      const created = await adminCreateUser(token, {
        username: newUsername.trim(),
        password: newPassword,
        role: newRole,
      });
      setCreateOpen(false);
      setNewUsername("");
      setNewPassword("");
      setNewRole("user");
      toast.success(`已创建用户「${created.username}」`, {
        description: `角色：${ROLE_META[created.role].label}`,
      });
      await loadUsers();
    } catch (err) {
      setError(err instanceof Error ? err.message : "创建用户失败");
    } finally {
      setBusy(false);
    }
  };

  const openEditModal = (u: UserProfile) => {
    setError(null);
    setEditingUser(u);
    setEditRole(u.role);
    setEditDisabled(u.disabled);
    setResetPassword("");
  };

  const handleSaveEdit = async (e: FormEvent) => {
    e.preventDefault();
    if (!editingUser) return;
    setBusy(true);
    setError(null);
    try {
      const updated = await adminUpdateUser(token, editingUser.id, {
        role: editRole,
        disabled: editDisabled,
        password: resetPassword.trim() || undefined,
      });
      setEditingUser(null);
      setResetPassword("");
      toast.success(`已更新用户「${updated.username}」的权限与账号状态`);
      await loadUsers();
    } catch (err) {
      setError(err instanceof Error ? err.message : "更新用户失败");
    } finally {
      setBusy(false);
    }
  };

  const confirmDeleteUser = async () => {
    if (!deletingUser) return;
    const target = deletingUser;
    setBusy(true);
    setError(null);
    try {
      await adminDeleteUser(token, target.id);
      setDeletingUser(null);
      toast.success(`已删除用户「${target.username}」`);
      await loadUsers();
    } catch (err) {
      setError(err instanceof Error ? err.message : "删除用户失败");
    } finally {
      setBusy(false);
    }
  };

  if (currentUserRole !== "admin") {
    return (
      <Card>
        <Card.Content>
          <EmptyState className="flex flex-col items-center gap-3 py-16 text-center">
            <Surface variant="secondary" className="flex h-12 w-12 items-center justify-center rounded-2xl text-muted">
              <UserShieldIcon className="h-6 w-6" />
            </Surface>
            <div className="text-base font-semibold text-foreground">仅管理员可管理多用户账号</div>
            <p className="max-w-sm text-xs text-muted">
              当前账号属于普通成员或只读角色。如需创建或调整其他成员权限，请联系系统管理员。
            </p>
          </EmptyState>
        </Card.Content>
      </Card>
    );
  }

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-4 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-foreground">用户</h1>
          <p className="mt-0.5 text-xs text-muted">管理实例下的多用户账号（UUID v7 标识）、角色权限与停用状态</p>
        </div>
        <div className="flex flex-wrap items-center gap-3">
          <SearchField
            aria-label="搜索用户名、昵称或邮箱"
            value={query}
            onChange={setQuery}
            variant="secondary"
            className="w-64"
          >
            <SearchField.Group>
              <SearchField.SearchIcon />
              <SearchField.Input placeholder="搜索用户名、昵称或邮箱..." />
              <SearchField.ClearButton />
            </SearchField.Group>
          </SearchField>

          <Button
            variant="primary"
            size="sm"
            onPress={() => {
              setError(null);
              setCreateOpen(true);
            }}
            className="h-9 px-4"
          >
            <PlusIcon className="h-4 w-4" />
            <span>添加用户</span>
          </Button>
        </div>
      </div>

      <KPIGroup aria-label="用户概览指标">
        <KPI>
          <KPI.Header>
            <KPI.Title>总用户数</KPI.Title>
          </KPI.Header>
          <KPI.Content>
            <KPI.Value value={stats.total} className="tabular-nums">
              {() => formatExactNumber(stats.total)}
            </KPI.Value>
          </KPI.Content>
        </KPI>
        <KPIGroup.Separator />
        <KPI>
          <KPI.Header>
            <KPI.Title>活跃管理员</KPI.Title>
          </KPI.Header>
          <KPI.Content>
            <KPI.Value value={stats.admins} className="text-accent tabular-nums">
              {() => formatExactNumber(stats.admins)}
            </KPI.Value>
          </KPI.Content>
        </KPI>
        <KPIGroup.Separator />
        <KPI>
          <KPI.Header>
            <KPI.Title>已停用账号</KPI.Title>
          </KPI.Header>
          <KPI.Content>
            <KPI.Value value={stats.disabled} className="tabular-nums">
              {() => formatExactNumber(stats.disabled)}
            </KPI.Value>
          </KPI.Content>
        </KPI>
      </KPIGroup>

      {error && (
        <Alert status="danger">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Description>{error}</Alert.Description>
          </Alert.Content>
        </Alert>
      )}

      {loading && users.length === 0 ? (
        <TableRowsSkeleton rows={6} columns={5} />
      ) : users.length === 0 ? (
        <Card>
          <Card.Content>
            <EmptyState className="py-14 text-center text-xs text-muted">未找到匹配的用户账号</EmptyState>
          </Card.Content>
        </Card>
      ) : (
        <Table>
          <Table.ScrollContainer>
            <Table.Content aria-label="用户清单">
              <Table.Header>
                <Table.Column isRowHeader>用户</Table.Column>
                <Table.Column>系统角色</Table.Column>
                <Table.Column>状态</Table.Column>
                <Table.Column>创建时间</Table.Column>
                <Table.Column className="text-right">操作</Table.Column>
              </Table.Header>
              <Table.Body>
                {users.map((u) => {
                  const isSelf = u.id === currentUserId;
                  const roleMeta = ROLE_META[u.role] ?? { label: u.role, color: "default" as const };
                  return (
                    <Table.Row key={u.id} id={u.id}>
                      <Table.Cell>
                        <div className="flex items-center gap-3">
                          <Avatar size="sm" color={u.role === "admin" ? "accent" : "default"} variant="soft">
                            {u.avatar_url ? <Avatar.Image src={u.avatar_url} alt={u.display_name || u.username} /> : null}
                            <Avatar.Fallback>
                              {(u.display_name || u.username).slice(0, 1).toUpperCase()}
                            </Avatar.Fallback>
                          </Avatar>
                          <div className="flex min-w-0 flex-col">
                            <div className="flex flex-wrap items-center gap-2">
                              <span className="font-medium text-foreground">{u.display_name || u.username}</span>
                              {u.display_name && u.display_name !== u.username && (
                                <span className="font-mono text-xs text-muted">@{u.username}</span>
                              )}
                              {isSelf && (
                                <Chip size="sm" variant="soft" color="accent">
                                  <Chip.Label>当前账号</Chip.Label>
                                </Chip>
                              )}
                            </div>
                            <span className="truncate text-[11px] text-muted">
                              {u.email
                                ? `${u.email}${u.email_verified ? "（已验证）" : ""}`
                                : u.id}
                            </span>
                          </div>
                        </div>
                      </Table.Cell>
                      <Table.Cell>
                        <Chip size="sm" variant="soft" color={roleMeta.color}>
                          <Chip.Label>{roleMeta.label}</Chip.Label>
                        </Chip>
                      </Table.Cell>
                      <Table.Cell>
                        <Chip size="sm" variant="soft" color={u.disabled ? "danger" : "success"}>
                          <Chip.Label>{u.disabled ? "已停用" : "正常"}</Chip.Label>
                        </Chip>
                      </Table.Cell>
                      <Table.Cell className="text-xs text-muted tabular-nums">
                        {formatDate(u.created_at)}
                      </Table.Cell>
                      <Table.Cell>
                        <div className="flex items-center justify-end gap-2">
                          <Button size="sm" variant="secondary" onPress={() => openEditModal(u)}>
                            编辑
                          </Button>
                          <Button
                            size="sm"
                            variant="danger-soft"
                            isDisabled={busy || isSelf}
                            onPress={() => setDeletingUser(u)}
                          >
                            删除
                          </Button>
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

      {/* 添加用户弹窗 */}
      <Modal.Backdrop isOpen={createOpen} onOpenChange={setCreateOpen}>
        <Modal.Container size="md">
          <Modal.Dialog>
            <Modal.CloseTrigger />
            <Modal.Header>
              <Modal.Heading>添加用户</Modal.Heading>
              <p className="mt-1 text-xs text-muted">创建新账号（自动生成 UUID v7 主键）并分配系统角色</p>
            </Modal.Header>
            <Form onSubmit={(e) => void handleCreate(e)}>
              <Modal.Body className="flex flex-col gap-4">
                <TextField fullWidth variant="secondary" value={newUsername} onChange={setNewUsername} isRequired>
                  <Label>用户名</Label>
                  <Input placeholder="3–64 位字母数字或 ._@-" />
                </TextField>

                <TextField
                  fullWidth
                  variant="secondary"
                  type="password"
                  value={newPassword}
                  onChange={setNewPassword}
                  isRequired
                >
                  <Label>初始密码</Label>
                  <Input placeholder="至少 8 位密码" />
                </TextField>

                <div className="flex flex-col gap-1.5">
                  <Label className="text-xs font-medium text-foreground">系统角色</Label>
                  <ToggleButtonGroup
                    fullWidth
                    size="sm"
                    selectionMode="single"
                    disallowEmptySelection
                    selectedKeys={new Set([newRole])}
                    onSelectionChange={(keys) => {
                      const first = [...keys][0];
                      if (first) setNewRole(String(first) as SystemRole);
                    }}
                  >
                    {(["user", "view-only", "admin"] as const).map((r) => (
                      <ToggleButton key={r} id={r}>
                        {ROLE_META[r].label}
                      </ToggleButton>
                    ))}
                  </ToggleButtonGroup>
                </div>
              </Modal.Body>
              <Modal.Footer>
                <Button type="button" size="sm" variant="secondary" onPress={() => setCreateOpen(false)}>
                  取消
                </Button>
                <Button type="submit" size="sm" variant="primary" isDisabled={busy}>
                  {busy && <Spinner size="sm" color="current" />}
                  <span>{busy ? "创建中..." : "确认创建"}</span>
                </Button>
              </Modal.Footer>
            </Form>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>

      {/* 编辑用户弹窗 */}
      <Modal.Backdrop
        isOpen={Boolean(editingUser)}
        onOpenChange={(open) => {
          if (!open) setEditingUser(null);
        }}
      >
        <Modal.Container size="md">
          <Modal.Dialog>
            <Modal.CloseTrigger />
            {editingUser && (
              <>
                <Modal.Header>
                  <Modal.Heading>编辑用户 · {editingUser.username}</Modal.Heading>
                  <p className="mt-1 text-xs text-muted">
                    停用账号、变更角色或重置密码后，该用户所有已登录会话将即时失效
                  </p>
                </Modal.Header>
                <Form onSubmit={(e) => void handleSaveEdit(e)}>
                  <Modal.Body className="flex flex-col gap-4">
                    <div className="flex flex-col gap-1.5">
                      <Label className="text-xs font-medium text-foreground">系统角色</Label>
                      <ToggleButtonGroup
                        fullWidth
                        size="sm"
                        selectionMode="single"
                        disallowEmptySelection
                        selectedKeys={new Set([editRole])}
                        onSelectionChange={(keys) => {
                          const first = [...keys][0];
                          if (first) setEditRole(String(first) as SystemRole);
                        }}
                      >
                        {(["user", "view-only", "admin"] as const).map((r) => (
                          <ToggleButton key={r} id={r} isDisabled={editingUser.id === currentUserId && r !== "admin"}>
                            {ROLE_META[r].label}
                          </ToggleButton>
                        ))}
                      </ToggleButtonGroup>
                    </div>

                    <Surface variant="secondary" className="flex items-center justify-between rounded-xl px-4 py-3">
                      <div>
                        <div className="text-xs font-medium text-foreground">启用该账号</div>
                        <div className="text-[11px] text-muted">关闭后将禁止登录并立即吊销全部活跃会话</div>
                      </div>
                      <Switch
                        isSelected={!editDisabled}
                        isDisabled={editingUser.id === currentUserId}
                        onChange={(selected) => setEditDisabled(!selected)}
                        aria-label="启用该账号"
                      >
                        <Switch.Content>
                          <Switch.Control>
                            <Switch.Thumb />
                          </Switch.Control>
                        </Switch.Content>
                      </Switch>
                    </Surface>

                    <TextField
                      fullWidth
                      variant="secondary"
                      type="password"
                      value={resetPassword}
                      onChange={setResetPassword}
                    >
                      <Label>重置登录密码（可选）</Label>
                      <Input placeholder="留空表示保持原密码不变（至少 8 位）" />
                    </TextField>
                  </Modal.Body>
                  <Modal.Footer>
                    <Button type="button" size="sm" variant="secondary" onPress={() => setEditingUser(null)}>
                      取消
                    </Button>
                    <Button type="submit" size="sm" variant="primary" isDisabled={busy}>
                      {busy && <Spinner size="sm" color="current" />}
                      <span>{busy ? "保存中..." : "保存更改"}</span>
                    </Button>
                  </Modal.Footer>
                </Form>
              </>
            )}
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>

      <ConfirmDialog
        isOpen={Boolean(deletingUser)}
        title="确认删除用户"
        description={
          deletingUser
            ? `确定要永久删除用户「${deletingUser.username}」吗？该账号的所有活跃会话将被立即撤销，此操作不可撤销。`
            : ""
        }
        confirmLabel="确认删除"
        isPending={busy}
        onConfirm={confirmDeleteUser}
        onClose={() => setDeletingUser(null)}
      />
    </div>
  );
}
