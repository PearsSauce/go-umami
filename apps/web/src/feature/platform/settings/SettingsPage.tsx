import { Tabs } from "@heroui/react";
import { useState } from "react";

import type { PublicSiteSettings, StepUpTicketResponse, SystemRole } from "../../../shared/apiClient";
import { FORM_READING_MAX_WIDTH_CLASS } from "../../../shared/layoutWidth";
import { ApiKeyManager } from "../../iam/apikey/ApiKeyManager";
import { SecurityCenter } from "../../iam/security/SecurityCenter";
import { ProfilePasswordCard } from "../../iam/user/ProfilePasswordCard";
import { PlatformSettingsPanel } from "./PlatformSettingsPanel";

export interface SettingsPageProps {
  token: string;
  username: string;
  userRole: SystemRole;
  onProfileChanged?: () => void | Promise<void>;
  onSiteSettingsSaved?: (next: PublicSiteSettings) => void;
}

export function SettingsPage({
  token,
  username,
  userRole,
  onProfileChanged,
  onSiteSettingsSaved,
}: SettingsPageProps) {
  const [latestStepUp, setLatestStepUp] = useState<StepUpTicketResponse | null>(null);

  return (
    <div className={`flex w-full ${FORM_READING_MAX_WIDTH_CLASS} flex-col gap-6`}>
      <div>
        <h1 className="text-2xl font-semibold tracking-tight text-foreground">设置</h1>
        <p className="mt-0.5 text-xs text-muted">管理个人档案、密码与双因素安全、开放 API 密钥、网站品牌及实例配置</p>
      </div>

      <Tabs defaultSelectedKey="security" className="w-full">
        <Tabs.ListContainer>
          <Tabs.List aria-label="设置分类">
            <Tabs.Tab id="security">
              账号与安全
              <Tabs.Indicator />
            </Tabs.Tab>
            <Tabs.Tab id="apikeys">
              API 密钥
              <Tabs.Indicator />
            </Tabs.Tab>
            {userRole === "admin" && (
              <Tabs.Tab id="system">
                网站与系统设置
                <Tabs.Indicator />
              </Tabs.Tab>
            )}
          </Tabs.List>
        </Tabs.ListContainer>

        <Tabs.Panel id="security" className="pt-5">
          <div className="flex flex-col gap-5">
            <ProfilePasswordCard
              token={token}
              username={username}
              role={userRole}
              onProfileChanged={onProfileChanged}
            />
            <SecurityCenter token={token} username={username} onStepUpIssued={setLatestStepUp} />
          </div>
        </Tabs.Panel>

        <Tabs.Panel id="apikeys" className="pt-5">
          <ApiKeyManager token={token} userRole={userRole} />
        </Tabs.Panel>

        {userRole === "admin" && (
          <Tabs.Panel id="system" className="pt-5">
            <PlatformSettingsPanel
              token={token}
              latestStepUp={latestStepUp}
              onSiteSettingsSaved={onSiteSettingsSaved}
            />
          </Tabs.Panel>
        )}
      </Tabs>
    </div>
  );
}
