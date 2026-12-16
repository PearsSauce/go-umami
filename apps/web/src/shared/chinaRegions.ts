export interface ChinaProvinceEntry {
  /** 与 cn.topo.json `properties.s` 一致的规范省级简称（34 个省级行政区）。 */
  shortName: string;
  /** 标准 ISO 3166-2:CN 字母代码。 */
  isoCode: string;
  /** 历史 ISO 3166-2:CN 数字代码（GB/T 2260 前两位）。 */
  numericCode: string;
  /** 常见英文/拼音别名（全小写）。 */
  aliases: string[];
}

export const CHINA_PROVINCES: readonly ChinaProvinceEntry[] = [
  { shortName: "北京", isoCode: "CN-BJ", numericCode: "11", aliases: ["beijing", "peking", "bj"] },
  { shortName: "天津", isoCode: "CN-TJ", numericCode: "12", aliases: ["tianjin", "tientsin", "tj"] },
  { shortName: "河北", isoCode: "CN-HE", numericCode: "13", aliases: ["hebei", "he"] },
  { shortName: "山西", isoCode: "CN-SX", numericCode: "14", aliases: ["shanxi", "sx"] },
  {
    shortName: "内蒙古",
    isoCode: "CN-NM",
    numericCode: "15",
    aliases: ["inner mongolia", "nei mongol", "neimenggu", "nei menggu", "nm"],
  },
  { shortName: "辽宁", isoCode: "CN-LN", numericCode: "21", aliases: ["liaoning", "ln"] },
  { shortName: "吉林", isoCode: "CN-JL", numericCode: "22", aliases: ["jilin", "jl"] },
  { shortName: "黑龙江", isoCode: "CN-HL", numericCode: "23", aliases: ["heilongjiang", "hl"] },
  { shortName: "上海", isoCode: "CN-SH", numericCode: "31", aliases: ["shanghai", "sh"] },
  { shortName: "江苏", isoCode: "CN-JS", numericCode: "32", aliases: ["jiangsu", "js"] },
  { shortName: "浙江", isoCode: "CN-ZJ", numericCode: "33", aliases: ["zhejiang", "zj"] },
  { shortName: "安徽", isoCode: "CN-AH", numericCode: "34", aliases: ["anhui", "ah"] },
  { shortName: "福建", isoCode: "CN-FJ", numericCode: "35", aliases: ["fujian", "fj"] },
  { shortName: "江西", isoCode: "CN-JX", numericCode: "36", aliases: ["jiangxi", "jx"] },
  { shortName: "山东", isoCode: "CN-SD", numericCode: "37", aliases: ["shandong", "sd"] },
  { shortName: "河南", isoCode: "CN-HA", numericCode: "41", aliases: ["henan", "ha"] },
  { shortName: "湖北", isoCode: "CN-HB", numericCode: "42", aliases: ["hubei", "hb"] },
  { shortName: "湖南", isoCode: "CN-HN", numericCode: "43", aliases: ["hunan", "hn"] },
  { shortName: "广东", isoCode: "CN-GD", numericCode: "44", aliases: ["guangdong", "canton", "gd"] },
  { shortName: "广西", isoCode: "CN-GX", numericCode: "45", aliases: ["guangxi", "guangxi zhuang", "gx"] },
  { shortName: "海南", isoCode: "CN-HI", numericCode: "46", aliases: ["hainan", "hi"] },
  { shortName: "重庆", isoCode: "CN-CQ", numericCode: "50", aliases: ["chongqing", "chungking", "cq"] },
  { shortName: "四川", isoCode: "CN-SC", numericCode: "51", aliases: ["sichuan", "szechuan", "sc"] },
  { shortName: "贵州", isoCode: "CN-GZ", numericCode: "52", aliases: ["guizhou", "gz"] },
  { shortName: "云南", isoCode: "CN-YN", numericCode: "53", aliases: ["yunnan", "yn"] },
  { shortName: "西藏", isoCode: "CN-XZ", numericCode: "54", aliases: ["tibet", "xizang", "xz"] },
  { shortName: "陕西", isoCode: "CN-SN", numericCode: "61", aliases: ["shaanxi", "sn"] },
  { shortName: "甘肃", isoCode: "CN-GS", numericCode: "62", aliases: ["gansu", "gs"] },
  { shortName: "青海", isoCode: "CN-QH", numericCode: "63", aliases: ["qinghai", "qh"] },
  { shortName: "宁夏", isoCode: "CN-NX", numericCode: "64", aliases: ["ningxia", "ningxia hui", "nx"] },
  { shortName: "新疆", isoCode: "CN-XJ", numericCode: "65", aliases: ["xinjiang", "xinjiang uygur", "xj"] },
  { shortName: "台湾", isoCode: "CN-TW", numericCode: "71", aliases: ["taiwan", "tw"] },
  { shortName: "香港", isoCode: "CN-HK", numericCode: "91", aliases: ["hong kong", "hongkong", "hk"] },
  { shortName: "澳门", isoCode: "CN-MO", numericCode: "92", aliases: ["macao", "macau", "mo"] },
];

const CN_CODE_TO_SHORT = new Map<string, string>();
const CN_BARE_CODE_TO_SHORT = new Map<string, string>();
const CN_NAME_TO_SHORT = new Map<string, string>();

for (const entry of CHINA_PROVINCES) {
  const isoUpper = entry.isoCode.toUpperCase();
  const suffix = isoUpper.slice(3);
  CN_CODE_TO_SHORT.set(isoUpper, entry.shortName);
  CN_CODE_TO_SHORT.set(`CN-${entry.numericCode}`, entry.shortName);
  if (entry.shortName === "香港") CN_CODE_TO_SHORT.set("CN-81", entry.shortName);
  if (entry.shortName === "澳门") CN_CODE_TO_SHORT.set("CN-82", entry.shortName);

  CN_BARE_CODE_TO_SHORT.set(suffix, entry.shortName);
  CN_BARE_CODE_TO_SHORT.set(entry.numericCode, entry.shortName);
  if (entry.shortName === "香港") CN_BARE_CODE_TO_SHORT.set("81", entry.shortName);
  if (entry.shortName === "澳门") CN_BARE_CODE_TO_SHORT.set("82", entry.shortName);

  CN_NAME_TO_SHORT.set(entry.shortName, entry.shortName);
  for (const alias of entry.aliases) {
    if (alias.length > 2) {
      CN_NAME_TO_SHORT.set(alias, entry.shortName);
    }
  }
}

function stripProvinceSuffix(raw: string): string {
  return raw
    .trim()
    .toLowerCase()
    .replace(/(壮族自治区|回族自治区|维吾尔自治区|特别行政区|自治区|省|市)$/u, "")
    .replace(/\s+(province|municipality|autonomous region|special administrative region|sar|sheng|shi)$/i, "")
    .replace(/\s+/g, " ")
    .trim();
}

/**
 * 将 ISO 3166-2（如 CN-GD、CN-44、TW-TPE、HK-NKT、MO-*）、英文省名或带行政后缀的中文省名
 * 解析为 cn.topo.json 对应的 34 省规范中文简称；非中国地区返回 null。
 */
export function lookupChinaProvinceName(raw: string, country?: string): string | null {
  const trimmed = raw.trim();
  const countryUpper = (country ?? "").trim().toUpperCase();
  if (!trimmed) {
    if (countryUpper === "TW") return "台湾";
    if (countryUpper === "HK") return "香港";
    if (countryUpper === "MO") return "澳门";
    return null;
  }

  const upper = trimmed.toUpperCase().replace(/_/g, "-");

  // 1. 标准 CN-XX / CN-数字 编码
  const directCode = CN_CODE_TO_SHORT.get(upper);
  if (directCode) return directCode;

  // 2. 港澳台子区划 ISO 3166-2 代码（如 TW-TPE、HK-NKT、MO-*）
  if (upper === "TW" || upper.startsWith("TW-")) return "台湾";
  if (upper === "HK" || upper.startsWith("HK-")) return "香港";
  if (upper === "MO" || upper.startsWith("MO-")) return "澳门";

  // 3. 明确归属中国时的两位缩写或两位数字区划码（如 BJ / GD / 11 / 44）
  if (countryUpper === "CN" || countryUpper === "TW" || countryUpper === "HK" || countryUpper === "MO") {
    const bareHit = CN_BARE_CODE_TO_SHORT.get(upper);
    if (bareHit) return bareHit;
  }

  // 4. 中文省名（去行政后缀）与英文/拼音省名
  const stripped = stripProvinceSuffix(trimmed);
  const nameHit = CN_NAME_TO_SHORT.get(stripped);
  if (nameHit) return nameHit;

  // 5. 国家码明确为港澳台时统一映射至对应省级行政区
  if (countryUpper === "TW") return "台湾";
  if (countryUpper === "HK") return "香港";
  if (countryUpper === "MO") return "澳门";

  return null;
}

/**
 * 归一化中国 34 省匹配键（供 2D 中国热力图与筛选状态比对使用）。
 */
export function normalizeChinaProvinceName(raw: string, country?: string): string {
  const resolved = lookupChinaProvinceName(raw, country);
  if (resolved) return resolved;
  return stripProvinceSuffix(raw);
}

const HAS_CJK_RE = /[\u4e00-\u9fff]/;

/**
 * 格式化「省 / 州」主列表与筛选标签：将 CN-GD / TW-TPE / Guangdong 等呈现为「广东 (CN-GD)」，
 * 已为中文省名或非中国州名保持原样。
 */
export function formatRegionDisplayName(raw: string, country?: string): string {
  const trimmed = raw.trim();
  if (!trimmed || trimmed === "(direct)") return "(未知)";
  const shortName = lookupChinaProvinceName(trimmed, country);
  if (!shortName) return trimmed;
  if (HAS_CJK_RE.test(trimmed)) return trimmed;
  return `${shortName} (${trimmed})`;
}

/**
 * 格式化紧凑地区上下文（城市副标题、实时访问流、会话轨迹）：将 CN-GD / Beijing 简化为中文省名。
 */
export function formatRegionShortName(raw: string, country?: string): string {
  const trimmed = raw.trim();
  if (!trimmed || trimmed === "(direct)") return "";
  const shortName = lookupChinaProvinceName(trimmed, country);
  return shortName ?? trimmed;
}
