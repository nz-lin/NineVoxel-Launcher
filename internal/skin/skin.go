package skin

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	// FaceSize 是头像区域边长（像素）：Minecraft 头部的脸与帽子层都是 8×8。
	FaceSize = 8

	// FaceBytes 是一层 8×8 RGBA 像素的字节数（行优先，每像素 R,G,B,A）。
	FaceBytes = FaceSize * FaceSize * 4

	// MaxSkinBytes 是单张皮肤纹理允许的最大响应体（1 MiB）。
	// 标准 64×64 皮肤只有几 KiB，留足余量同时防止异常大文件。
	MaxSkinBytes = 1 << 20

	// faceOriginX / faceOriginY 是基础脸部在皮肤纹理中的左上角坐标。
	faceOriginX = 8
	faceOriginY = 8

	// hatOriginX / hatOriginY 是帽子层在 64×64 新格式皮肤中的左上角坐标。
	hatOriginX = 40
	hatOriginY = 8

	// fetchTimeout 是单次皮肤请求的默认超时；启动链路不能被皮肤拖住。
	fetchTimeout = 5 * time.Second
)

// ErrInvalidSkin 表示响应体不是可用的 Minecraft 皮肤纹理（尺寸或 PNG 解码不合法）。
var ErrInvalidSkin = errors.New("skin: invalid texture")

// Face 是从皮肤纹理裁出的 8×8 脸部像素（基础层 + 可选帽子层）。
type Face struct {
	// Base 是基础脸部 8×8 RGBA 像素，长度固定为 FaceBytes。
	Base []byte

	// Hat 是帽子层 8×8 RGBA 像素，长度固定为 FaceBytes；没有帽子层或全透明时为 nil。
	Hat []byte
}

// Base64 返回基础脸部像素的标准 Base64（覆盖层通过 JVM 属性接收）。
func (f Face) Base64() string {
	return base64.StdEncoding.EncodeToString(f.Base)
}

// HatBase64 返回帽子层像素的标准 Base64；没有帽子层时返回空串。
func (f Face) HatBase64() string {
	if len(f.Hat) == 0 {
		return ""
	}
	return base64.StdEncoding.EncodeToString(f.Hat)
}

// DecodeFace 从皮肤 PNG 解码并裁出 8×8 脸部像素。
//
// 仅接受宽度 ≥64、高度 ≥32 的纹理：64×32 旧格式只有基础层；64×64 新格式额外裁出
// (40,8) 的帽子层，若整层全透明则视为没有帽子层（Hat 为 nil）。
func DecodeFace(pngBytes []byte) (Face, error) {
	if len(pngBytes) == 0 {
		return Face{}, fmt.Errorf("%w: empty body", ErrInvalidSkin)
	}
	decoded, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return Face{}, fmt.Errorf("%w: %v", ErrInvalidSkin, err)
	}
	bounds := decoded.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width < 64 || height < 32 {
		return Face{}, fmt.Errorf("%w: unsupported size %dx%d", ErrInvalidSkin, width, height)
	}

	base := cropRGBA(decoded, bounds.Min.X+faceOriginX, bounds.Min.Y+faceOriginY)
	face := Face{Base: base}
	if height >= 64 {
		hat := cropRGBA(decoded, bounds.Min.X+hatOriginX, bounds.Min.Y+hatOriginY)
		if hasVisiblePixel(hat) {
			face.Hat = hat
		}
	}
	return face, nil
}

// AvatarDataURL 把皮肤 PNG 裁成 8×8 头像 PNG 并返回 data URL。
//
// 帽子层按 alpha 叠加在基础层之上；输出 8×8 原始分辨率，由前端以
// `image-rendering: pixelated` 放大，避免额外重采样造成模糊。
func AvatarDataURL(pngBytes []byte) (string, error) {
	face, err := DecodeFace(pngBytes)
	if err != nil {
		return "", err
	}
	composited := compositeFace(face)
	encoded := &bytes.Buffer{}
	if encodeErr := png.Encode(encoded, composited); encodeErr != nil {
		return "", fmt.Errorf("skin: encode avatar: %w", encodeErr)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(encoded.Bytes()), nil
}

// Fetch 下载皮肤纹理原始字节。
//
// 只接受 HTTP 200 且不超过 MaxSkinBytes 的响应；调用方应传入带超时的 ctx。
func Fetch(ctx context.Context, client *http.Client, rawURL string) ([]byte, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return nil, errors.New("skin: empty url")
	}
	if client == nil {
		client = http.DefaultClient
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, trimmed, nil)
	if err != nil {
		return nil, fmt.Errorf("skin: build request: %w", err)
	}
	request.Header.Set("User-Agent", "NineVoxelLauncher")
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("skin: fetch: %w", err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, response.Body)
		_ = response.Body.Close()
	}()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("skin: fetch status %d", response.StatusCode)
	}
	limited := io.LimitReader(response.Body, MaxSkinBytes+1)
	body, readErr := io.ReadAll(limited)
	if readErr != nil {
		return nil, fmt.Errorf("skin: read body: %w", readErr)
	}
	if len(body) > MaxSkinBytes {
		return nil, fmt.Errorf("%w: body larger than %d bytes", ErrInvalidSkin, MaxSkinBytes)
	}
	return body, nil
}

// cacheEntry 是一次成功解码的缓存项。
type cacheEntry struct {
	face     Face
	dataURL  string
	hasImage bool
}

// Cache 按皮肤地址缓存裁剪结果，避免列表刷新/重复启动时反复请求同一张皮肤。
//
// 皮肤地址通常带内容哈希（纹理变化会换 URL），因此成功结果不做时间过期；
// 失败不缓存，下一次调用自然重试。缓存条目上限由 maxEntries 限制，超出后整体清空重来，
// 不做 LRU：实际账号数远小于上限。
type Cache struct {
	mu         sync.Mutex
	entries    map[string]cacheEntry
	maxEntries int
	client     *http.Client
}

// NewCache 构造一个皮肤缓存；client 为 nil 时使用带默认超时的 http.Client。
func NewCache(client *http.Client) *Cache {
	if client == nil {
		client = &http.Client{Timeout: fetchTimeout}
	}
	return &Cache{
		entries:    make(map[string]cacheEntry),
		maxEntries: 64,
		client:     client,
	}
}

// defaultCache 是进程级共享缓存。
var defaultCache = NewCache(nil)

// FetchFace 从皮肤地址拉取并裁剪出脸部像素（带缓存）。
func FetchFace(ctx context.Context, rawURL string) (Face, error) {
	return defaultCache.FetchFace(ctx, rawURL)
}

// FetchAvatarDataURL 从皮肤地址拉取、裁剪并合成 8×8 头像 data URL（带缓存）。
func FetchAvatarDataURL(ctx context.Context, rawURL string) (string, error) {
	return defaultCache.FetchAvatarDataURL(ctx, rawURL)
}

// FetchFace 是 Cache 的实例方法，语义同包级 FetchFace。
func (c *Cache) FetchFace(ctx context.Context, rawURL string) (Face, error) {
	key := strings.TrimSpace(rawURL)
	if key == "" {
		return Face{}, errors.New("skin: empty url")
	}
	if entry, ok := c.lookup(key); ok {
		return cloneFace(entry.face), nil
	}
	body, err := Fetch(ctx, c.client, key)
	if err != nil {
		return Face{}, err
	}
	face, err := DecodeFace(body)
	if err != nil {
		return Face{}, err
	}
	c.store(key, cacheEntry{face: cloneFace(face)})
	return cloneFace(face), nil
}

// FetchAvatarDataURL 是 Cache 的实例方法，语义同包级 FetchAvatarDataURL。
func (c *Cache) FetchAvatarDataURL(ctx context.Context, rawURL string) (string, error) {
	key := strings.TrimSpace(rawURL)
	if key == "" {
		return "", errors.New("skin: empty url")
	}
	if entry, ok := c.lookup(key); ok && entry.hasImage {
		return entry.dataURL, nil
	}
	body, err := Fetch(ctx, c.client, key)
	if err != nil {
		return "", err
	}
	face, err := DecodeFace(body)
	if err != nil {
		return "", err
	}
	composited := compositeFace(face)
	encoded := &bytes.Buffer{}
	if encodeErr := png.Encode(encoded, composited); encodeErr != nil {
		return "", fmt.Errorf("skin: encode avatar: %w", encodeErr)
	}
	dataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(encoded.Bytes())
	c.store(key, cacheEntry{face: cloneFace(face), dataURL: dataURL, hasImage: true})
	return dataURL, nil
}

// lookup 读取缓存条目（不存在时返回 false）。
func (c *Cache) lookup(key string) (cacheEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	return entry, ok
}

// store 写入缓存条目；达到上限时清空后写入，防止无界增长。
func (c *Cache) store(key string, entry cacheEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= c.maxEntries {
		c.entries = make(map[string]cacheEntry)
	}
	c.entries[key] = entry
}

// cropRGBA 从图像中裁出 8×8 区域并转为行优先非预乘 RGBA 字节。
//
// 用 NRGBAModel 而不是 At().RGBA()：后者返回预乘 alpha（半透明帽子像素的颜色会失真），
// 而覆盖层与 PNG 合成都按非预乘 RGBA 处理。
func cropRGBA(src image.Image, originX, originY int) []byte {
	out := make([]byte, 0, FaceBytes)
	for row := 0; row < FaceSize; row++ {
		for col := 0; col < FaceSize; col++ {
			pixel := color.NRGBAModel.Convert(src.At(originX+col, originY+row)).(color.NRGBA)
			out = append(out, pixel.R, pixel.G, pixel.B, pixel.A)
		}
	}
	return out
}

// hasVisiblePixel 判断一层像素里是否存在非全透明像素。
func hasVisiblePixel(pixels []byte) bool {
	for i := 3; i < len(pixels); i += 4 {
		if pixels[i] != 0 {
			return true
		}
	}
	return false
}

// compositeFace 把基础层与帽子层按 alpha 合成为 8×8 NRGBA 图像。
func compositeFace(face Face) *image.NRGBA {
	out := image.NewNRGBA(image.Rect(0, 0, FaceSize, FaceSize))
	for i := 0; i < FaceBytes; i += 4 {
		dr, dg, db, da := face.Base[i], face.Base[i+1], face.Base[i+2], face.Base[i+3]
		if len(face.Hat) == FaceBytes {
			sr, sg, sb, sa := face.Hat[i], face.Hat[i+1], face.Hat[i+2], face.Hat[i+3]
			if sa != 0 {
				dr, dg, db, da = over(dr, dg, db, da, sr, sg, sb, sa)
			}
		}
		out.Pix[i] = dr
		out.Pix[i+1] = dg
		out.Pix[i+2] = db
		out.Pix[i+3] = da
	}
	return out
}

// over 把源像素（非预乘）按 alpha 叠加到目标像素上，返回混合后的非预乘 RGBA。
func over(dr, dg, db, da, sr, sg, sb, sa byte) (byte, byte, byte, byte) {
	saF := float64(sa) / 255
	daF := float64(da) / 255
	outA := saF + daF*(1-saF)
	if outA <= 0 {
		return 0, 0, 0, 0
	}
	mix := func(s, d byte) byte {
		value := (float64(s)*saF + float64(d)*daF*(1-saF)) / outA
		if value < 0 {
			value = 0
		}
		if value > 255 {
			value = 255
		}
		return byte(value + 0.5)
	}
	return mix(sr, dr), mix(sg, dg), mix(sb, db), byte(outA*255 + 0.5)
}

// cloneFace 深拷贝像素切片，避免缓存被调用方修改。
func cloneFace(face Face) Face {
	cloned := Face{}
	if len(face.Base) > 0 {
		cloned.Base = append([]byte(nil), face.Base...)
	}
	if len(face.Hat) > 0 {
		cloned.Hat = append([]byte(nil), face.Hat...)
	}
	return cloned
}
