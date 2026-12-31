/**
 * 账号头像：展示 Minecraft 皮肤纹理中的「头部」。
 *
 * 为什么不能直接把皮肤 PNG 当头像：
 *   - 微软 / Yggdrasil 返回的是 64×64（或 64×32）的完整皮肤纹理，
 *     直接 `<img>` 会把整个人（头 + 身体 + 四肢）显示出来；
 *   - 头像只应显示 8×8 的脸部区域（叠加 8×8 的帽子层，若存在）。
 *
 * 两条加载路径：
 *   - 首选（传了 `accountId`）：调用后端 `GetAccountAvatar`，由 Go 侧抓取皮肤并裁成
 *     8×8 PNG 的 data URL。WebView 不直接加载外部图片，既不受 Wails 自定义协议下
 *     外链加载限制影响，也不会被混合内容策略拦掉自建皮肤站的 http 地址；
 *   - 兜底（没有 `accountId` 或后端不可用）：用两层 `<img>` + 容器裁剪直接加载皮肤地址，
 *     底层定位于脸部（源坐标 8,8），上层叠加帽子层（源坐标 40,8，仅 64 高以上的新格式）。
 *     这样 Yggdrasil 自建皮肤站的地址仍可直接工作，不需要把 UUID 发给第三方。
 *
 * 两条路径都失败（无皮肤或加载失败）时显示首字母色块（底色按名字哈希稳定生成）。
 */
import React, { useEffect, useMemo, useState } from 'react'

import { fetchAccountAvatar } from '../services/account'

/** 官方纹理域名：这些域名的 http 地址统一升级到 https。 */
const OFFICIAL_TEXTURE_SUFFIXES = ['.minecraft.net', '.mojang.com']
const OFFICIAL_TEXTURE_HOSTS = ['textures.minecraft.net', 'minecraft.net', 'mojang.com']

/** 后端头像缓存：键为 `accountId|skinUrl`，皮肤地址变化会自然失效。 */
const backendAvatarCache = new Map<string, string>()

/** 缓存上限：超出后整体清空，避免长时间运行无限增长。 */
const BACKEND_AVATAR_CACHE_LIMIT = 128

/**
 * 读取后端裁剪好的头像 data URL（带进程内缓存）。
 *
 * @param accountId 账号本地 id
 * @param skinUrl 当前皮肤地址（参与缓存键，皮肤变更后重新获取）
 * @returns 头像 data URL；无皮肤返回空字符串；请求失败返回 null
 */
async function loadBackendAvatar(accountId: string, skinUrl: string): Promise<string | null> {
  const key = `${accountId}|${skinUrl}`
  const cached = backendAvatarCache.get(key)
  if (cached !== undefined) {
    return cached
  }
  try {
    const dataURL = await fetchAccountAvatar(accountId)
    if (backendAvatarCache.size >= BACKEND_AVATAR_CACHE_LIMIT) {
      backendAvatarCache.clear()
    }
    backendAvatarCache.set(key, dataURL)
    return dataURL
  } catch {
    // 网络抖动或后端不可用时不缓存失败结果，下次渲染仍可重试。
    return null
  }
}

/**
 * 规范化皮肤地址。
 *
 * WebView 会拦截 https 页面里的 http 图片（混合内容），表现为「头像加载失败」。
 * 只对 Mojang 官方域名升级协议；自建 Yggdrasil 皮肤站可能是 http 或自签证书，
 * 强制改写会让本可用的纹理失效，因此原样保留。
 *
 * @param raw 原始皮肤地址
 * @returns 规范化后的地址；空输入返回空字符串
 */
function normalizeSkinURL(raw: string | null | undefined): string {
  const trimmed = (raw ?? '').trim()
  if (trimmed === '') {
    return ''
  }
  try {
    const parsed = new URL(trimmed)
    if (parsed.protocol !== 'http:') {
      return trimmed
    }
    const host = parsed.hostname.toLowerCase()
    const official =
      OFFICIAL_TEXTURE_HOSTS.includes(host) ||
      OFFICIAL_TEXTURE_SUFFIXES.some((suffix) => host.endsWith(suffix))
    if (!official) {
      return trimmed
    }
    parsed.protocol = 'https:'
    return parsed.toString()
  } catch {
    return trimmed
  }
}

/** 按名字生成稳定的头像底色（没有皮肤时使用）。 */
function fallbackBackground(name: string): string {
  let hash = 0
  for (const char of name) {
    hash = (hash * 31 + (char.codePointAt(0) ?? 0)) % 360
  }
  return `linear-gradient(135deg, hsl(${hash} 60% 42%), hsl(${(hash + 38) % 360} 65% 30%))`
}

/** 账号头像的属性。 */
export interface AccountAvatarProps {
  /** 玩家名（用于无皮肤时的首字母与可访问标签）。 */
  name: string

  /** 皮肤纹理地址；空表示没有皮肤。 */
  skinUrl?: string | null

  /** 账号本地 id；提供时优先由后端裁剪头像。 */
  accountId?: string

  /** 头像边长（px）。 */
  size?: number

  /** 额外的容器样式（圆角、边框、文字大小等）。 */
  className?: string
}

/**
 * 渲染 Minecraft 玩家头像（头部裁剪）。
 *
 * @param props 头像属性
 * @returns 头像元素；无皮肤或加载失败时显示首字母色块
 */
export const AccountAvatar: React.FC<AccountAvatarProps> = ({
  name,
  skinUrl,
  accountId,
  size = 40,
  className = '',
}) => {
  const normalizedSkinURL = useMemo(() => normalizeSkinURL(skinUrl), [skinUrl])
  const trimmedAccountId = (accountId ?? '').trim()
  const [loadFailed, setLoadFailed] = useState(false)
  const [skinHeight, setSkinHeight] = useState(0)
  const [backendAvatar, setBackendAvatar] = useState('')

  // 地址变化时重置加载状态（同一组件复用不同账号的场景）。
  useEffect(() => {
    setLoadFailed(false)
    setSkinHeight(0)
  }, [normalizedSkinURL])

  // 有账号 id 时向后端要裁剪好的头像 data URL；组件卸载或依赖变化后丢弃过期结果。
  useEffect(() => {
    setBackendAvatar('')
    if (trimmedAccountId === '') {
      return undefined
    }
    let cancelled = false
    void loadBackendAvatar(trimmedAccountId, normalizedSkinURL).then((dataURL) => {
      if (!cancelled && dataURL) {
        setBackendAvatar(dataURL)
      }
    })
    return () => {
      cancelled = true
    }
  }, [trimmedAccountId, normalizedSkinURL])

  const letter = (name.trim().charAt(0) || '?').toUpperCase()
  const showBackend = backendAvatar !== ''
  const showDirectSkin = !showBackend && normalizedSkinURL !== '' && !loadFailed
  const pixelated: React.CSSProperties = { imageRendering: 'pixelated' }

  // 源纹理 64px 宽 → 显示 size；源脸 8px → 显示 size，因此整图宽度为 8×size。
  const scaledSkinSize = size * 8

  return (
    <div
      className={`relative shrink-0 overflow-hidden ${className}`}
      style={{ width: size, height: size }}
      role="img"
      aria-label={`${name} 的头像`}
    >
      {!showBackend && !showDirectSkin && (
        <span
          className="absolute inset-0 flex items-center justify-center font-bold text-white"
          style={{ background: fallbackBackground(name) }}
          aria-hidden="true"
        >
          {letter}
        </span>
      )}

      {/* 后端裁剪好的 8×8 头像（已叠加帽子层），直接铺满容器。 */}
      {showBackend && (
        <img
          src={backendAvatar}
          alt=""
          aria-hidden="true"
          draggable={false}
          referrerPolicy="no-referrer"
          className="absolute inset-0 select-none"
          style={{ ...pixelated, width: size, height: size }}
        />
      )}

      {showDirectSkin && (
        <>
          {/* 底层：脸部（源坐标 8,8） */}
          <img
            src={normalizedSkinURL}
            alt=""
            aria-hidden="true"
            draggable={false}
            referrerPolicy="no-referrer"
            className="absolute max-w-none select-none"
            style={{
              ...pixelated,
              width: scaledSkinSize,
              height: scaledSkinSize,
              left: -size,
              top: -size,
            }}
            onLoad={(event) => {
              setSkinHeight(event.currentTarget.naturalHeight)
            }}
            onError={() => {
              setLoadFailed(true)
            }}
          />
          {/* 上层：帽子（源坐标 40,8），仅 64 高以上的新格式皮肤存在 */}
          {skinHeight >= 64 && (
            <img
              src={normalizedSkinURL}
              alt=""
              aria-hidden="true"
              draggable={false}
              referrerPolicy="no-referrer"
              className="absolute max-w-none select-none"
              style={{
                ...pixelated,
                width: scaledSkinSize,
                height: scaledSkinSize,
                left: -5 * size,
                top: -size,
              }}
            />
          )}
        </>
      )}
    </div>
  )
}
