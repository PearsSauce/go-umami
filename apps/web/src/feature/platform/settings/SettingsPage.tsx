import { Tabs } from "@heroui/react";
import { useState } from "react";

import type { StepUpTicketResponse } from "../../../shared/apiClient";
import { ApiKeyManager } from "../../iam/apikey/ApiKeyManager";
import { SecurityCenter } from "../../iam/security/SecurityCenter";
import { PlatformSettingsPanel } from "./PlatformSettingsPanel";

export interface SettingsPageProps {
  token: string;
  username: string;
}

export function SettingsPage({ token, username }: SettingsPageProps) {
  const [latestStepUp, setLatestStepUp] = useState<StepUpTicketResponse | null>(null);

  return (
    <div className="flex flex-col gap-6">
      <div>
        <h1 className="text-2xl font-semibold tracking-tight text-foreground">设置</h1>
        <p className="mt-0.5 text-xs text-muted">管理账户安全、开放 API 密钥与实例运行配置</p>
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
            <Tabs.Tab id="system">
              系统设置
              <Tabs.Indicator />
            </Tabs.Tab>
          </Tabs.List>
        </Tabs.ListContainer>

        <Tabs.Panel id="security" className="pt-5">
          <SecurityCenter token={token} username={username} onStepUpIssued={setLatestStepUp} />
        </Tabs.Panel>

        <Tabs.Panel id="apikeys" className="pt-5">
          <ApiKeyManager token={token} />
        </Tabs.Panel>

        <Tabs.Panel id="system" className="pt-5">
          <PlatformSettingsPanel token={token} latestStepUp={latestStepUp} />
        </Tabs.Panel>
      </Tabs>
    </div>
  );
}
