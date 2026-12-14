import { Alert, Avatar, Button, Card, Chip, Input, Label, Switch, TextField } from "@heroui/react";
import { type FormEvent, useCallback, useEffect, useMemo, useState } from "react";

import {
  adminCreateUser,
  adminDeleteUser,
  adminListUsers,
  adminUpdateUser,
  type SystemRole,
  type UserProfile,
} from "../../../shared/apiClient";
import { CloseIcon, PlusIcon, UserShieldIcon } from "../../../shared/icons";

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
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  // 新建用户弹窗状态
  const [createOpen, setCreateOpen] = useState(false);
  const [newUsername, setNewUsername] = useState("");
  const [newPassword, setNewPassword] = useState("");
  const [newRole, setNewRole] = useState<SystemRole>("user");

  // 编辑用户弹窗状态
  const [editingUser, setEditingUser] = useState<UserProfile | null>(null);
  const [editRole, setEditRole] = useState<SystemRole>("user");
  const [editDisabled, setEditDisabled] = useState(false);
  const [resetPassword, setResetPassword] = useState("");

  const loadUsers = useCallback(
    async (searchText?: string) => {
      if (currentUserRole !== "admin") {
        setLoading(false);
        return;
      }
      setLoading(true);
      setError(null);
      try {
        const res = await adminListUsers(token, { q: searchText ?? query, limit: 100 });
        setUsers(res.items);
        setTotal(res.total);
      } catch (err) {
        setError(err instanceof Error ? err.message : "加载用户列表失败");
      } finally {
        setLoading(false);
      }
    },
    [token, currentUserRole, query],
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
    setNotice(null);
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
      setNotice(`已创建用户「${created.username}」（角色：${ROLE_META[created.role].label}）。`);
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
    setNotice(null);
    try {
      const updated = await adminUpdateUser(token, editingUser.id, {
        role: editRole,
        disabled: editDisabled,
        password: resetPassword.trim() || undefined,
      });
      setEditingUser(null);
      setResetPassword("");
      setNotice(`已更新用户「${updated.username}」的权限与账号状态。`);
      await loadUsers();
    } catch (err) {
      setError(err instanceof Error ? err.message : "更新用户失败");
    } finally {
      setBusy(false);
    }
  };

  const handleDelete = async (u: UserProfile) => {
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      await adminDeleteUser(token, u.id);
      setNotice(`已删除用户「${u.username}」。`);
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
        <Card.Content className="flex flex-col items-center gap-3 py-16 text-center">
          <div className="flex h-12 w-12 items-center justify-center rounded-2xl bg-surface-secondary text-muted">
            <UserShieldIcon className="h-6 w-6" />
          </div>
          <div className="text-base font-semibold text-foreground">仅管理员可管理多用户账号</div>
          <p className="max-w-sm text-xs text-muted">
            当前账号属于普通成员或只读角色。如需创建或调整其他成员权限，请联系系统管理员。
          </p>
        </Card.Content>
      </Card>
    );
  }

  return (
    <div className="flex flex-col gap-6">
      {/* 顶部标题栏与操作区 */}
      <div className="flex flex-col gap-4 sm:flex-row sm:items-center sm:justify-between">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-foreground">用户</h1>
          <p className="mt-0.5 text-xs text-muted">管理实例下的多用户账号、角色权限、停用状态与口令重置</p>
        </div>
        <div className="flex items-center gap-3">
          <Input
            variant="secondary"
            aria-label="搜索用户名"
            placeholder="搜索用户名..."
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            className="w-56"
          />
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

      {/* 概览指标条 */}
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
        <Card>
          <Card.Content className="flex flex-col gap-1 py-4">
            <span className="text-xs font-medium text-muted">总用户数</span>
            <span className="text-2xl font-bold tracking-tight text-foreground tabular-nums">{stats.total}</span>
          </Card.Content>
        </Card>
        <Card>
          <Card.Content className="flex flex-col gap-1 py-4">
            <span className="text-xs font-medium text-muted">活跃管理员</span>
            <span className="text-2xl font-bold tracking-tight text-accent tabular-nums">{stats.admins}</span>
          </Card.Content>
        </Card>
        <Card>
          <Card.Content className="flex flex-col gap-1 py-4">
            <span className="text-xs font-medium text-muted">已停用账号</span>
            <span className="text-2xl font-bold tracking-tight text-foreground tabular-nums">{stats.disabled}</span>
          </Card.Content>
        </Card>
      </div>

      {notice && (
        <Alert status="accent">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Description>{notice}</Alert.Description>
          </Alert.Content>
        </Alert>
      )}
      {error && (
        <Alert status="danger">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Description>{error}</Alert.Description>
          </Alert.Content>
        </Alert>
      )}

      {/* 用户清单主表 */}
      <Card className="overflow-hidden p-0">
        <div className="overflow-x-auto">
          <table className="w-full border-collapse text-left text-[13.5px]">
            <thead>
              <tr className="border-b border-border/70 text-xs text-muted">
                <th className="px-6 py-3.5 font-medium">用户</th>
                <th className="px-5 py-3.5 font-medium">系统角色</th>
                <th className="px-5 py-3.5 font-medium">状态</th>
                <th className="px-5 py-3.5 font-medium">创建时间</th>
                <th className="px-6 py-3.5 text-right font-medium">操作</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-border/60">
              {users.map((u) => {
                const isSelf = u.id === currentUserId;
                const roleMeta = ROLE_META[u.role] ?? { label: u.role, color: "default" as const };
                return (
                  <tr key={u.id} className="transition-colors hover:bg-surface-secondary/50">
                    <td className="px-6 py-3.5">
                      <div className="flex items-center gap-3">
                        <Avatar size="sm" color={u.role === "admin" ? "accent" : "default"} variant="soft">
                          <Avatar.Fallback>{u.username.slice(0, 1).toUpperCase()}</Avatar.Fallback>
                        </Avatar>
                        <div className="flex items-center gap-2">
                          <span className="font-medium text-foreground">{u.username}</span>
                          {isSelf && (
                            <Chip size="sm" variant="soft" color="accent">
                              <Chip.Label>当前账号</Chip.Label>
                            </Chip>
                          )}
                        </div>
                      </div>
                    </td>
                    <td className="px-5 py-3.5">
                      <Chip size="sm" variant="soft" color={roleMeta.color}>
                        <Chip.Label>{roleMeta.label}</Chip.Label>
                      </Chip>
                    </td>
                    <td className="px-5 py-3.5">
                      <Chip size="sm" variant="soft" color={u.disabled ? "danger" : "success"}>
                        <Chip.Label>{u.disabled ? "已停用" : "正常"}</Chip.Label>
                      </Chip>
                    </td>
                    <td className="px-5 py-3.5 text-xs text-muted tabular-nums">
                      {new Date(u.created_at).toLocaleDateString()}
                    </td>
                    <td className="px-6 py-3.5">
                      <div className="flex items-center justify-end gap-2">
                        <Button size="sm" variant="secondary" onPress={() => openEditModal(u)}>
                          编辑
                        </Button>
                        <Button
                          size="sm"
                          variant="danger-soft"
                          isDisabled={busy || isSelf}
                          onPress={() => void handleDelete(u)}
                        >
                          删除
                        </Button>
                      </div>
                    </td>
                  </tr>
                );
              })}
              {!loading && users.length === 0 && (
                <tr>
                  <td colSpan={5} className="py-14 text-center text-xs text-muted">
                    未找到匹配的用户账号
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </Card>

      {/* 添加用户弹窗 */}
      {createOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/45 p-4 backdrop-blur-[2px]">
          <Card className="w-full max-w-md p-2 shadow-2xl">
            <Card.Header className="flex flex-row items-center justify-between pb-2">
              <div>
                <Card.Title className="text-base">添加用户</Card.Title>
                <Card.Description>创建新账号并分配系统角色，立即可以登录工作区</Card.Description>
              </div>
              <Button isIconOnly size="sm" variant="ghost" aria-label="关闭弹窗" onPress={() => setCreateOpen(false)}>
                <CloseIcon className="h-4 w-4" />
              </Button>
            </Card.Header>
            <Card.Content>
              <form onSubmit={(e) => void handleCreate(e)} className="flex flex-col gap-4">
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
                  <span className="text-xs font-medium text-foreground">系统角色</span>
                  <div className="grid grid-cols-3 gap-2">
                    {(["user", "view-only", "admin"] as const).map((r) => (
                      <Button
                        key={r}
                        type="button"
                        size="sm"
                        variant={newRole === r ? "primary" : "secondary"}
                        onPress={() => setNewRole(r)}
                      >
                        {ROLE_META[r].label}
                      </Button>
                    ))}
                  </div>
                </div>

                <div className="mt-2 flex justify-end gap-2">
                  <Button type="button" size="sm" variant="secondary" onPress={() => setCreateOpen(false)}>
                    取消
                  </Button>
                  <Button type="submit" size="sm" variant="primary" isDisabled={busy}>
                    {busy ? "创建中..." : "确认创建"}
                  </Button>
                </div>
              </form>
            </Card.Content>
          </Card>
        </div>
      )}

      {/* 编辑用户弹窗 */}
      {editingUser && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/45 p-4 backdrop-blur-[2px]">
          <Card className="w-full max-w-md p-2 shadow-2xl">
            <Card.Header className="flex flex-row items-center justify-between pb-2">
              <div>
                <Card.Title className="text-base">编辑用户 · {editingUser.username}</Card.Title>
                <Card.Description>停用账号、变更角色或重置密码后，该用户所有已登录会话将即时失效</Card.Description>
              </div>
              <Button isIconOnly size="sm" variant="ghost" aria-label="关闭弹窗" onPress={() => setEditingUser(null)}>
                <CloseIcon className="h-4 w-4" />
              </Button>
            </Card.Header>
            <Card.Content>
              <form onSubmit={(e) => void handleSaveEdit(e)} className="flex flex-col gap-4">
                <div className="flex flex-col gap-1.5">
                  <span className="text-xs font-medium text-foreground">系统角色</span>
                  <div className="grid grid-cols-3 gap-2">
                    {(["user", "view-only", "admin"] as const).map((r) => (
                      <Button
                        key={r}
                        type="button"
                        size="sm"
                        variant={editRole === r ? "primary" : "secondary"}
                        isDisabled={editingUser.id === currentUserId && r !== "admin"}
                        onPress={() => setEditRole(r)}
                      >
                        {ROLE_META[r].label}
                      </Button>
                    ))}
                  </div>
                </div>

                <div className="flex items-center justify-between rounded-xl bg-surface-secondary px-4 py-3">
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
                    <Switch.Control>
                      <Switch.Thumb />
                    </Switch.Control>
                  </Switch>
                </div>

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

                <div className="mt-2 flex justify-end gap-2">
                  <Button type="button" size="sm" variant="secondary" onPress={() => setEditingUser(null)}>
                    取消
                  </Button>
                  <Button type="submit" size="sm" variant="primary" isDisabled={busy}>
                    {busy ? "保存中..." : "保存更改"}
                  </Button>
                </div>
              </form>
            </Card.Content>
          </Card>
        </div>
      )}
    </div>
  );
}
