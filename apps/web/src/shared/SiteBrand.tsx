import { Link } from "@heroui/react";
import { useEffect, useState } from "react";

import type { PublicSiteSettings } from "./apiClient";
import { UmamiLogoIcon } from "./icons";

export interface BrandLogoProps {
  logoUrl?: string;
  siteName?: string;
  className?: string;
}

export function BrandLogo({ logoUrl, siteName = "Umami", className = "h-6 w-6" }: BrandLogoProps) {
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    setFailed(false);
  }, [logoUrl]);

  const trimmed = logoUrl?.trim() ?? "";
  if (trimmed && !failed) {
    return (
      <img
        src={trimmed}
        alt={siteName}
        className={`${className} shrink-0 rounded-md object-contain`}
        onError={() => setFailed(true)}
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
