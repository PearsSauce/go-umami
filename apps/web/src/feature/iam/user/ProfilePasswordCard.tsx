import { Alert, Avatar, Button, Card, Chip, Form, Input, Label, Spinner, TextField } from "@heroui/react";
import { type FormEvent, useState } from "react";

import { changeMyPassword, type SystemRole } from "../../../shared/apiClient";

export interface ProfilePasswordCardProps {
  token: string;
  username: string;
  role: SystemRole;
}

const ROLE_BADGE: Record<SystemRole, { label: string; color: "accent" | "default" | "warning" }> = {
  admin: { label: "系统管理员", color: "accent" },
  user: { label: "标准成员", color: "default" },
  "view-only": { label: "只读访客", color: "warning" },
};

export function ProfilePasswordCard({ token, username, role }: ProfilePasswordCardProps) {
  const [currentPassword, setCurrentPassword] = useState("");
  const [newPassword, setNewPassword] = useState("");
  const [confirmPassword, setConfirmPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    setError(null);
    setNotice(null);
    if (!currentPassword || !newPassword) {
      setError("请输入当前密码与新密码");
      return;
    }
    if (newPassword.length < 8) {
      setError("新密码长度至少为 8 个字符");
      return;
    }
    if (newPassword !== confirmPassword) {
      setError("两次输入的新密码不一致");
      return;
    }
    setBusy(true);
    try {
      await changeMyPassword(token, {
        current_password: currentPassword,
        new_password: newPassword,
      });
      setCurrentPassword("");
      setNewPassword("");
      setConfirmPassword("");
      setNotice("密码已更新，其余已登录设备会话已自动下线。");
    } catch (err) {
      setError(err instanceof Error ? err.message : "修改密码失败");
    } finally {
      setBusy(false);
    }
  };

  const badge = ROLE_BADGE[role];

  return (
    <Card>
      <Card.Header className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div className="flex items-center gap-3">
          <Avatar size="md" color="accent" variant="soft">
            <Avatar.Fallback>{username.slice(0, 1).toUpperCase() || "U"}</Avatar.Fallback>
          </Avatar>
          <div>
            <div className="flex items-center gap-2">
              <Card.Title className="text-base">{username}</Card.Title>
              <Chip size="sm" variant="soft" color={badge.color}>
                <Chip.Label>{badge.label}</Chip.Label>
              </Chip>
            </div>
            <Card.Description>修改个人登录密码后，当前会话保持登录，其余设备将立即失效</Card.Description>
          </div>
        </div>
      </Card.Header>
      <Card.Content>
        <Form onSubmit={(e) => void handleSubmit(e)} className="flex flex-col gap-4">
          <div className="grid grid-cols-1 gap-4 md:grid-cols-3">
            <TextField
              fullWidth
              variant="secondary"
              type="password"
              value={currentPassword}
              onChange={setCurrentPassword}
            >
              <Label>当前密码</Label>
              <Input autoComplete="current-password" placeholder="输入当前登录密码" />
            </TextField>
            <TextField fullWidth variant="secondary" type="password" value={newPassword} onChange={setNewPassword}>
              <Label>新密码</Label>
              <Input autoComplete="new-password" placeholder="至少 8 位字符" />
            </TextField>
            <TextField
              fullWidth
              variant="secondary"
              type="password"
              value={confirmPassword}
              onChange={setConfirmPassword}
            >
              <Label>确认新密码</Label>
              <Input autoComplete="new-password" placeholder="再次输入新密码" />
            </TextField>
          </div>

          {notice && (
            <Alert status="success">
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

          <div className="flex justify-end">
            <Button type="submit" size="sm" variant="primary" isDisabled={busy}>
              {busy && <Spinner size="sm" color="current" />}
              <span>{busy ? "更新中..." : "更新密码"}</span>
            </Button>
          </div>
        </Form>
      </Card.Content>
    </Card>
  );
}
