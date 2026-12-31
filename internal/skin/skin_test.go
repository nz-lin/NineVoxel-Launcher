package skin

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// makeSkinPNG 生成一张测试用皮肤 PNG：指定尺寸，脸部 (8,8) 起点画 8×8 红色像素，
// height≥64 且 withHat 为 true 时在 (40,8) 画半透明绿色帽子层（左上角 2×2）；
// 其余区域保持全透明。
func makeSkinPNG(t *testing.T, width, height int, withHat bool) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < FaceSize; y++ {
		for x := 0; x < FaceSize; x++ {
			img.SetNRGBA(faceOriginX+x, faceOriginY+y, color.NRGBA{R: 200, G: 50, B: 40, A: 255})
		}
	}
	if withHat {
		for y := 0; y < 2; y++ {
			for x := 0; x < 2; x++ {
				img.SetNRGBA(hatOriginX+x, hatOriginY+y, color.NRGBA{R: 0, G: 200, B: 0, A: 128})
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("编码测试皮肤失败: %v", err)
	}
	return buf.Bytes()
}

func TestDecodeFaceModernSkin(t *testing.T) {
	raw := makeSkinPNG(t, 64, 64, true)
	face, err := DecodeFace(raw)
	if err != nil {
		t.Fatalf("DecodeFace 失败: %v", err)
	}
	if len(face.Base) != FaceBytes {
		t.Fatalf("基础层长度 = %d，期望 %d", len(face.Base), FaceBytes)
	}
	if len(face.Hat) != FaceBytes {
		t.Fatalf("帽子层长度 = %d，期望 %d", len(face.Hat), FaceBytes)
	}
	// 第 0 像素应为脸部红色 (200,50,40,255)。
	if got := [4]byte{face.Base[0], face.Base[1], face.Base[2], face.Base[3]}; got != [4]byte{200, 50, 40, 255} {
		t.Fatalf("脸部首像素 = %v，期望红色", got)
	}
	// 帽子层左上角像素应为 (0,200,0,128)。
	if got := [4]byte{face.Hat[0], face.Hat[1], face.Hat[2], face.Hat[3]}; got != [4]byte{0, 200, 0, 128} {
		t.Fatalf("帽子层首像素 = %v，期望半透明绿色", got)
	}
	// 帽子层其余像素全透明：第 2 列第 0 行（行优先第 2 个像素）应为 alpha=0。
	if face.Hat[2*4+3] != 0 {
		t.Fatalf("帽子层第三个像素应全透明，alpha=%d", face.Hat[2*4+3])
	}
	if decoded, err := base64.StdEncoding.DecodeString(face.Base64()); err != nil || len(decoded) != FaceBytes {
		t.Fatalf("Base64 输出不合法: len=%d err=%v", len(decoded), err)
	}
	if face.HatBase64() == "" {
		t.Fatal("存在帽子层时 HatBase64 不应为空")
	}
}

func TestDecodeFaceLegacySkinHasNoHat(t *testing.T) {
	raw := makeSkinPNG(t, 64, 32, false)
	face, err := DecodeFace(raw)
	if err != nil {
		t.Fatalf("DecodeFace 失败: %v", err)
	}
	if len(face.Base) != FaceBytes {
		t.Fatalf("基础层长度 = %d", len(face.Base))
	}
	if face.Hat != nil {
		t.Fatal("64×32 旧格式不应有帽子层")
	}
	if face.HatBase64() != "" {
		t.Fatal("没有帽子层时 HatBase64 应为空")
	}
}

func TestDecodeFaceTransparentHatTreatedAsAbsent(t *testing.T) {
	raw := makeSkinPNG(t, 64, 64, false)
	face, err := DecodeFace(raw)
	if err != nil {
		t.Fatalf("DecodeFace 失败: %v", err)
	}
	if face.Hat != nil {
		t.Fatal("全透明帽子层应视为没有帽子层")
	}
}

func TestDecodeFaceRejectsInvalidInput(t *testing.T) {
	small := makeSkinPNG(t, 32, 32, false)
	if _, err := DecodeFace(small); err == nil {
		t.Fatal("32×32 纹理应被拒绝")
	}
	if _, err := DecodeFace([]byte("not a png")); err == nil {
		t.Fatal("损坏输入应被拒绝")
	}
	if _, err := DecodeFace(nil); err == nil {
		t.Fatal("空输入应被拒绝")
	}
}

func TestAvatarDataURLIs8x8PNGWithCompositedHat(t *testing.T) {
	raw := makeSkinPNG(t, 64, 64, true)
	dataURL, err := AvatarDataURL(raw)
	if err != nil {
		t.Fatalf("AvatarDataURL 失败: %v", err)
	}
	const prefix = "data:image/png;base64,"
	if !strings.HasPrefix(dataURL, prefix) {
		t.Fatalf("data URL 前缀不正确: %.40s", dataURL)
	}
	payload, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(dataURL, prefix))
	if err != nil {
		t.Fatalf("data URL Base64 不合法: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("头像 PNG 解码失败: %v", err)
	}
	if img.Bounds().Dx() != FaceSize || img.Bounds().Dy() != FaceSize {
		t.Fatalf("头像尺寸 = %dx%d，期望 8×8", img.Bounds().Dx(), img.Bounds().Dy())
	}
	// 左上角被半透明绿色帽子覆盖：R 被压低、G 升高。
	r, g, _, a := img.At(0, 0).RGBA()
	if a>>8 != 255 {
		t.Fatalf("合成后 alpha = %d，期望不透明", a>>8)
	}
	if g>>8 <= r>>8 {
		t.Fatalf("帽子层未合成到基础层上: r=%d g=%d", r>>8, g>>8)
	}
	// 未被帽子覆盖的像素保持脸部红色。
	r2, g2, _, _ := img.At(4, 4).RGBA()
	if r2>>8 != 200 || g2>>8 != 50 {
		t.Fatalf("脸部区域像素 = (%d,%d)，期望 (200,50)", r2>>8, g2>>8)
	}
}

func TestCacheFetchesOnceAndCachesDataURL(t *testing.T) {
	var requests int32
	raw := makeSkinPNG(t, 64, 64, true)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&requests, 1)
		writer.Header().Set("Content-Type", "image/png")
		_, _ = writer.Write(raw)
	}))
	defer server.Close()

	cache := NewCache(server.Client())
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	first, err := cache.FetchAvatarDataURL(ctx, server.URL+"/skin")
	if err != nil {
		t.Fatalf("首次获取头像失败: %v", err)
	}
	second, err := cache.FetchAvatarDataURL(ctx, server.URL+"/skin")
	if err != nil {
		t.Fatalf("二次获取头像失败: %v", err)
	}
	if first != second {
		t.Fatal("缓存命中的 data URL 应与首次一致")
	}
	if got := atomic.LoadInt32(&requests); got != 1 {
		t.Fatalf("皮肤请求次数 = %d，期望 1（应命中缓存）", got)
	}

	face, err := cache.FetchFace(ctx, server.URL+"/skin")
	if err != nil {
		t.Fatalf("缓存后取像素失败: %v", err)
	}
	if len(face.Base) != FaceBytes || len(face.Hat) != FaceBytes {
		t.Fatalf("像素长度不符: base=%d hat=%d", len(face.Base), len(face.Hat))
	}
	if got := atomic.LoadInt32(&requests); got != 1 {
		t.Fatalf("FetchFace 应复用缓存，请求次数 = %d", got)
	}
}

func TestCacheDoesNotCacheFailures(t *testing.T) {
	var requests int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&requests, 1)
		writer.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	cache := NewCache(server.Client())
	ctx := context.Background()
	if _, err := cache.FetchAvatarDataURL(ctx, server.URL+"/skin"); err == nil {
		t.Fatal("HTTP 500 应返回错误")
	}
	if _, err := cache.FetchAvatarDataURL(ctx, server.URL+"/skin"); err == nil {
		t.Fatal("HTTP 500 应返回错误")
	}
	if got := atomic.LoadInt32(&requests); got != 2 {
		t.Fatalf("失败不应被缓存，请求次数 = %d，期望 2", got)
	}
}

func TestFetchRejectsOversizedBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		chunk := bytes.Repeat([]byte{0}, 64*1024)
		for written := 0; written <= MaxSkinBytes; written += len(chunk) {
			_, _ = writer.Write(chunk)
		}
	}))
	defer server.Close()

	if _, err := Fetch(context.Background(), server.Client(), server.URL); err == nil {
		t.Fatal("超过 MaxSkinBytes 的响应应被拒绝")
	}
}
