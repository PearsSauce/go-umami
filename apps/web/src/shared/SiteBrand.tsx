import { Link } from "@heroui/react";
import { useEffect, useState } from "react";

import type { PublicSiteSettings } from "./apiClient";
import { UmamiLogoIcon } from "./icons";

export const DEFAULT_BRAND_LOGO_URL = "/logo.png";
export const DEFAULT_BRAND_FAVICON_URL = "/favicon.ico";

export interface BrandLogoProps {
  logoUrl?: string;
  siteName?: string;
  className?: string;
}

export function BrandLogo({ logoUrl, siteName = "Umami", className = "h-6 w-6" }: BrandLogoProps) {
  const [customFailed, setCustomFailed] = useState(false);
  const [defaultFailed, setDefaultFailed] = useState(false);

  useEffect(() => {
    setCustomFailed(false);
  }, [logoUrl]);

  const trimmed = logoUrl?.trim() ?? "";
  const useCustom = Boolean(trimmed) && !customFailed;
  if (useCustom) {
    return (
      <img
        src={trimmed}
        alt={siteName}
        className={`${className} shrink-0 rounded-md object-contain`}
        onError={() => setCustomFailed(true)}
      />
    );
  }
  if (!defaultFailed) {
    return (
      <img
        src={DEFAULT_BRAND_LOGO_URL}
        alt={siteName}
        className={`${className} shrink-0 object-contain`}
        onError={() => setDefaultFailed(true)}
      />
    );
  }
  return <UmamiLogoIcon className={`${className} shrink-0 text-foreground`} />;
}

export interface ComplianceFooterProps {
  siteSettings: Pick<PublicSiteSettings, "footer_copyright" | "icp_beian" | "public_security_beian">;
  className?: string;
}

export function ComplianceFooter({ siteSettings, className = "" }: ComplianceFooterProps) {
  const copyright = siteSettings.footer_copyright.trim();
  const icp = siteSettings.icp_beian.trim();
  const police = siteSettings.public_security_beian.trim();
  if (!copyright && !icp && !police) {
    return null;
  }

  return (
    <footer
      className={`flex flex-wrap items-center justify-center gap-x-3 gap-y-1 text-center text-xs text-muted ${className}`}
    >
      {copyright && <span>{copyright}</span>}
      {icp && (
        <Link
          href="https://beian.miit.gov.cn/"
          target="_blank"
          rel="noopener noreferrer"
          className="text-xs text-muted no-underline transition-colors hover:text-foreground"
        >
          {icp}
        </Link>
      )}
      {police && <span>{police}</span>}
    </footer>
  );
}
