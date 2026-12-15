export type LngLatBoundsTuple = [[number, number], [number, number]];

export interface CountryGeoEntry {
  code: string;
  numericId: string;
  name: string;
  lng: number;
  lat: number;
  /** 针对跨经线或含海外领地国家的精选主领土包围盒（[west, south], [east, north]）。 */
  focusBounds?: LngLatBoundsTuple;
}

const COUNTRY_GEO_LIST: CountryGeoEntry[] = [
  { code: "CN", numericId: "156", name: "中国", lng: 104.19, lat: 35.86, focusBounds: [[73.4, 18.0], [135.2, 53.7]] },
  { code: "HK", numericId: "344", name: "中国香港", lng: 114.17, lat: 22.32, focusBounds: [[113.8, 22.15], [114.5, 22.58]] },
  { code: "TW", numericId: "158", name: "中国台湾", lng: 121.0, lat: 23.7, focusBounds: [[119.3, 21.8], [122.1, 25.4]] },
  { code: "MO", numericId: "446", name: "中国澳门", lng: 113.54, lat: 22.2, focusBounds: [[113.5, 22.1], [113.62, 22.24]] },
  { code: "US", numericId: "840", name: "美国", lng: -98.58, lat: 39.83, focusBounds: [[-125.0, 24.4], [-66.8, 49.5]] },
  { code: "CA", numericId: "124", name: "加拿大", lng: -106.35, lat: 56.13, focusBounds: [[-141.0, 41.7], [-52.6, 70.5]] },
  { code: "GB", numericId: "826", name: "英国", lng: -2.4, lat: 54.4, focusBounds: [[-8.2, 49.9], [1.8, 60.9]] },
  { code: "DE", numericId: "276", name: "德国", lng: 10.45, lat: 51.17, focusBounds: [[5.8, 47.2], [15.1, 55.1]] },
  { code: "FR", numericId: "250", name: "法国", lng: 2.21, lat: 46.23, focusBounds: [[-5.2, 41.3], [9.6, 51.1]] },
  { code: "NL", numericId: "528", name: "荷兰", lng: 5.29, lat: 52.13, focusBounds: [[3.3, 50.7], [7.3, 53.6]] },
  { code: "ES", numericId: "724", name: "西班牙", lng: -3.75, lat: 40.46, focusBounds: [[-9.4, 35.9], [4.4, 43.8]] },
  { code: "IT", numericId: "380", name: "意大利", lng: 12.57, lat: 41.87, focusBounds: [[6.6, 36.6], [18.6, 47.1]] },
  { code: "SE", numericId: "752", name: "瑞典", lng: 18.64, lat: 60.13 },
  { code: "NO", numericId: "578", name: "挪威", lng: 8.47, lat: 60.47, focusBounds: [[4.5, 57.9], [31.2, 71.2]] },
  { code: "FI", numericId: "246", name: "芬兰", lng: 25.75, lat: 61.92 },
  { code: "DK", numericId: "208", name: "丹麦", lng: 9.5, lat: 56.26, focusBounds: [[8.0, 54.5], [15.2, 57.8]] },
  { code: "CH", numericId: "756", name: "瑞士", lng: 8.23, lat: 46.82 },
  { code: "AT", numericId: "040", name: "奥地利", lng: 14.55, lat: 47.52 },
  { code: "BE", numericId: "056", name: "比利时", lng: 4.47, lat: 50.5 },
  { code: "IE", numericId: "372", name: "爱尔兰", lng: -8.24, lat: 53.41 },
  { code: "PL", numericId: "616", name: "波兰", lng: 19.15, lat: 51.92 },
  { code: "CZ", numericId: "203", name: "捷克", lng: 15.47, lat: 49.82 },
  { code: "PT", numericId: "620", name: "葡萄牙", lng: -8.22, lat: 39.4, focusBounds: [[-9.6, 36.9], [-6.1, 42.2]] },
  { code: "RU", numericId: "643", name: "俄罗斯", lng: 95.32, lat: 61.52, focusBounds: [[27.0, 41.2], [178.0, 74.0]] },
  { code: "UA", numericId: "804", name: "乌克兰", lng: 31.17, lat: 48.38 },
  { code: "JP", numericId: "392", name: "日本", lng: 138.25, lat: 36.2, focusBounds: [[128.0, 30.0], [146.0, 45.6]] },
  { code: "KR", numericId: "410", name: "韩国", lng: 127.77, lat: 35.91, focusBounds: [[125.0, 33.1], [130.0, 38.7]] },
  { code: "SG", numericId: "702", name: "新加坡", lng: 103.82, lat: 1.35, focusBounds: [[103.6, 1.15], [104.1, 1.48]] },
  { code: "IN", numericId: "356", name: "印度", lng: 78.96, lat: 20.59, focusBounds: [[68.1, 6.7], [97.4, 35.6]] },
  { code: "AU", numericId: "036", name: "澳大利亚", lng: 133.78, lat: -25.27, focusBounds: [[112.9, -43.7], [153.7, -10.5]] },
  { code: "NZ", numericId: "554", name: "新西兰", lng: 174.89, lat: -40.9, focusBounds: [[166.4, -47.3], [178.6, -34.3]] },
  { code: "ID", numericId: "360", name: "印度尼西亚", lng: 113.92, lat: -0.79 },
  { code: "MY", numericId: "458", name: "马来西亚", lng: 101.98, lat: 4.21 },
  { code: "TH", numericId: "764", name: "泰国", lng: 100.99, lat: 15.87 },
  { code: "VN", numericId: "704", name: "越南", lng: 108.28, lat: 14.06 },
  { code: "PH", numericId: "608", name: "菲律宾", lng: 121.77, lat: 12.88 },
  { code: "BR", numericId: "076", name: "巴西", lng: -51.93, lat: -14.24 },
  { code: "MX", numericId: "484", name: "墨西哥", lng: -102.55, lat: 23.63 },
  { code: "AR", numericId: "032", name: "阿根廷", lng: -63.62, lat: -38.42 },
  { code: "CL", numericId: "152", name: "智利", lng: -71.54, lat: -35.68 },
  { code: "CO", numericId: "170", name: "哥伦比亚", lng: -74.3, lat: 4.57 },
  { code: "ZA", numericId: "710", name: "南非", lng: 22.94, lat: -30.56 },
  { code: "AE", numericId: "784", name: "阿联酋", lng: 53.85, lat: 23.42 },
  { code: "SA", numericId: "682", name: "沙特阿拉伯", lng: 45.08, lat: 23.89 },
  { code: "IL", numericId: "376", name: "以色列", lng: 34.85, lat: 31.05 },
  { code: "TR", numericId: "792", name: "土耳其", lng: 35.24, lat: 38.96 },
  { code: "EG", numericId: "818", name: "埃及", lng: 30.8, lat: 26.82 },
  { code: "NG", numericId: "566", name: "尼日利亚", lng: 8.68, lat: 9.08 },
  { code: "KE", numericId: "404", name: "肯尼亚", lng: 37.91, lat: -0.02 },
  { code: "PK", numericId: "586", name: "巴基斯坦", lng: 69.35, lat: 30.38 },
  { code: "BD", numericId: "050", name: "孟加拉国", lng: 90.36, lat: 23.68 },
  { code: "RO", numericId: "642", name: "罗马尼亚", lng: 24.97, lat: 45.94 },
  { code: "HU", numericId: "348", name: "匈牙利", lng: 19.5, lat: 47.16 },
  { code: "GR", numericId: "300", name: "希腊", lng: 21.82, lat: 39.07 },
  { code: "KZ", numericId: "398", name: "哈萨克斯坦", lng: 66.92, lat: 48.02 },
];

const BY_ALPHA2 = new Map<string, CountryGeoEntry>(COUNTRY_GEO_LIST.map((entry) => [entry.code, entry]));
const BY_NUMERIC = new Map<string, CountryGeoEntry>(COUNTRY_GEO_LIST.map((entry) => [entry.numericId, entry]));

export function lookupCountryByAlpha2(rawCode: string): CountryGeoEntry | null {
  const normalized = rawCode.trim().toUpperCase();
  if (!normalized || normalized.length !== 2) return null;
  return BY_ALPHA2.get(normalized) ?? null;
}

export function lookupCountryByNumericId(numericId: string | number | undefined): CountryGeoEntry | null {
  if (numericId === undefined) return null;
  const padded = String(numericId).padStart(3, "0");
  return BY_NUMERIC.get(padded) ?? null;
}
