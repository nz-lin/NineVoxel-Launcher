// 本文件负责把账号皮肤转换成覆盖层可绘制的头像像素。
//
// 覆盖层运行在游戏 JVM 里，不适合在游戏进程内联网或解码图片：启动器在构建启动计划时
// 抓取一次皮肤纹理并裁出 8×8 脸部/帽子层（见 internal/skin），再以 Base64 字符串随
// `-Dninevoxel.overlay.skinFace/skinHat` 属性传入 Agent。
//
// 失败一律降级为空串：覆盖层继续显示内置占位头像，绝不因为皮肤抓取失败阻塞启动。
package launch

import (
	"context"
	"strings"
	"time"

	"example.com/ninevoxel/launcher/internal/skin"
)

// overlaySkinFetchTimeout 是启动链路为皮肤抓取预留的最长时间。
// 超时按「无皮肤」处理，避免离线/慢网环境拖慢游戏启动。
const overlaySkinFetchTimeout = 3 * time.Second

// overlaySkinPayload 返回当前皮肤地址对应的覆盖层头像像素 Base64（脸部与帽子层）。
//
// 空地址、抓取失败或纹理不合法时返回两个空串；带缓存，同一皮肤地址只抓一次。
func overlaySkinPayload(skinURL string) (faceBase64, hatBase64 string) {
	trimmed := strings.TrimSpace(skinURL)
	if trimmed == "" {
		return "", ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), overlaySkinFetchTimeout)
	defer cancel()
	face, err := skin.FetchFace(ctx, trimmed)
	if err != nil {
		return "", ""
	}
	return face.Base64(), face.HatBase64()
}
