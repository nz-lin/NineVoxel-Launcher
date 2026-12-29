/**
 * 实例 Java 版本要求的展示格式化。
 *
 * 后端只在版本元数据确实声明 Java 大版本时才写入 javaVersion，
 * 因此空串代表「未知」，不能把 split 出来的 undefined 渲染到界面上。
 */
export function formatJavaRequirement(javaVersion: string | null | undefined): string {
  const text = (javaVersion ?? '').trim();
  if (!text) return '未知';
  const parts = text.split(/\s+/);
  // 与既有展示保持一致：'Java 21 (Vendor)' 只显示前两段。
  if (/^java$/i.test(parts[0])) {
    return parts[1] ? `${parts[0]} ${parts[1]}` : parts[0];
  }
  return text;
}