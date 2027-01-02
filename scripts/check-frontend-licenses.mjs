#!/usr/bin/env node
/**
 * 独立校验前端生产依赖的许可证结果。
 *
 * 输入是 `pnpm --dir frontend licenses list --prod --json` 的 JSON 输出：
 *   1. 所有声明的许可标识必须落在项目允许的白名单内；
 *   2. 扫描结果与 licenses/manifest.json 中的前端组件集合必须完全一致。
 *
 * 该脚本只读取数据，不修改清单；与 cmd/licensegen 的生成逻辑保持独立，
 * 用于在 CI 中捕获依赖变更后未更新许可产物或许可证类型越界。
 */
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const ALLOWED_LICENSES = new Set([
  'MIT',
  'ISC',
  'BSD-2-Clause',
  'BSD-3-Clause',
  'Apache-2.0',
  'OFL-1.1',
]);
const LICENSE_OPERATORS = new Set(['AND', 'OR', 'WITH']);

const inputPath = process.argv[2];
if (!inputPath) {
  console.error('用法: node scripts/check-frontend-licenses.mjs <pnpm-licenses.json>');
  process.exit(2);
}

const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const errors = [];

/** 解析 pnpm licenses list --prod --json 的输出为 name@version 集合。 */
function collectScannedPackages(raw) {
  const scanned = new Map();
  for (const [licenseKey, packages] of Object.entries(raw)) {
    if (!Array.isArray(packages)) {
      errors.push(`pnpm 许可结果中 ${licenseKey} 的值不是数组`);
      continue;
    }
    for (const pkg of packages) {
      if (!pkg || typeof pkg.name !== 'string') {
        errors.push(`pnpm 许可结果中存在缺少 name 的包: ${licenseKey}`);
        continue;
      }
      const versions = Array.isArray(pkg.versions) && pkg.versions.length > 0 ? pkg.versions : ['<unknown>'];
      for (const version of versions) {
        scanned.set(`${pkg.name}@${version}`, { name: pkg.name, version, licenseKey: String(licenseKey) });
      }
    }
  }
  return scanned;
}

/** 拆分 SPDX 表达式为许可标识，拒绝白名单之外的类型。 */
function validateLicenseExpression(expression, label) {
  const tokens = String(expression).match(/[A-Za-z0-9.+-]+/g) ?? [];
  if (tokens.length === 0) {
    errors.push(`${label} 的许可标识为空`);
    return;
  }
  for (const token of tokens) {
    if (LICENSE_OPERATORS.has(token.toUpperCase())) continue;
    if (!ALLOWED_LICENSES.has(token)) {
      errors.push(`${label} 使用了不在白名单内的许可: ${token}（表达式: ${expression}）`);
    }
  }
}

let raw;
try {
  raw = JSON.parse(fs.readFileSync(inputPath, 'utf8'));
} catch (error) {
  console.error(`读取 pnpm 许可结果失败: ${error.message}`);
  process.exit(1);
}

const scanned = collectScannedPackages(raw);
if (scanned.size === 0) {
  errors.push('pnpm 许可结果为空，未扫描到任何前端生产依赖');
}

for (const { name, version, licenseKey } of scanned.values()) {
  validateLicenseExpression(licenseKey, `${name}@${version}`);
}

let manifest;
try {
  manifest = JSON.parse(fs.readFileSync(path.join(repoRoot, 'licenses', 'manifest.json'), 'utf8'));
} catch (error) {
  console.error(`读取 licenses/manifest.json 失败: ${error.message}`);
  process.exit(1);
}

const manifestFrontend = new Map();
for (const component of Array.isArray(manifest.components) ? manifest.components : []) {
  if (component.group !== 'frontend') continue;
  const id = `${component.name}@${component.version}`;
  manifestFrontend.set(id, component);
  validateLicenseExpression(component.license, `manifest 中的 ${id}`);
}

for (const id of scanned.keys()) {
  if (!manifestFrontend.has(id)) {
    errors.push(`前端生产依赖 ${id} 未出现在 licenses/manifest.json 中`);
  }
}
for (const id of manifestFrontend.keys()) {
  if (!scanned.has(id)) {
    errors.push(`licenses/manifest.json 中的前端组件 ${id} 未出现在 pnpm 生产依赖扫描结果中`);
  }
}

if (errors.length > 0) {
  console.error('前端许可证独立扫描失败:');
  for (const error of errors) console.error(`  - ${error}`);
  process.exit(1);
}

console.log(`前端许可证独立扫描通过: ${scanned.size} 个生产依赖，许可类型均在白名单内且与 manifest 一致`);
