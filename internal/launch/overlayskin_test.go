package launch

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"testing"

	"example.com/ninevoxel/launcher/internal/skin"
)

// makeOverlayTestSkin 生成一张 64×64 皮肤：脸部为纯色，帽子层左上角 1×1 半透明。
func makeOverlayTestSkin(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.SetNRGBA(8+x, 8+y, color.NRGBA{R: 12, G: 34, B: 56, A: 255})
		}
	}
	img.SetNRGBA(40, 8, color.NRGBA{R: 200, G: 100, B: 50, A: 128})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("编码测试皮肤失败: %v", err)
	}
	return buf.Bytes()
}

// TestOverlaySkinPayloadEmptyForMissingURL 验证没有皮肤地址时直接返回空（不发起请求）。
func TestOverlaySkinPayloadEmptyForMissingURL(t *testing.T) {
	face, hat := overlaySkinPayload("   ")
	if face != "" || hat != "" {
		t.Fatalf("空地址应返回空像素，得到 face=%q hat=%q", face, hat)
	}
}

// TestOverlaySkinPayloadExtractsPixels 验证从真实 HTTP 皮肤地址裁出 8×8 脸部与帽子层像素。
func TestOverlaySkinPayloadExtractsPixels(t *testing.T) {
	raw := makeOverlayTestSkin(t)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "image/png")
		_, _ = writer.Write(raw)
	}))
	defer server.Close()

	faceEncoded, hatEncoded := overlaySkinPayload(server.URL + "/skin.png")
	if faceEncoded == "" {
		t.Fatal("应从皮肤中裁出脸部像素")
	}
	faceBytes, err := base64.StdEncoding.DecodeString(faceEncoded)
	if err != nil {
		t.Fatalf("脸部像素 Base64 不合法: %v", err)
	}
	if len(faceBytes) != skin.FaceBytes {
		t.Fatalf("脸部像素长度 = %d，期望 %d", len(faceBytes), skin.FaceBytes)
	}
	if got := [4]byte{faceBytes[0], faceBytes[1], faceBytes[2], faceBytes[3]}; got != [4]byte{12, 34, 56, 255} {
		t.Fatalf("脸部首像素 = %v，期望 (12,34,56,255)", got)
	}
	if hatEncoded == "" {
		t.Fatal("存在可见帽子层时应返回帽子层像素")
	}
	hatBytes, err := base64.StdEncoding.DecodeString(hatEncoded)
	if err != nil {
		t.Fatalf("帽子层像素 Base64 不合法: %v", err)
	}
	if len(hatBytes) != skin.FaceBytes {
		t.Fatalf("帽子层像素长度 = %d，期望 %d", len(hatBytes), skin.FaceBytes)
	}
	if got := [4]byte{hatBytes[0], hatBytes[1], hatBytes[2], hatBytes[3]}; got != [4]byte{200, 100, 50, 128} {
		t.Fatalf("帽子层首像素 = %v，期望 (200,100,50,128)", got)
	}
}

// TestOverlaySkinPayloadFallsBackOnBadURL 验证抓取失败时降级为空，不阻塞启动链路。
func TestOverlaySkinPayloadFallsBackOnBadURL(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	face, hat := overlaySkinPayload(server.URL + "/missing.png")
	if face != "" || hat != "" {
		t.Fatalf("抓取失败应返回空像素，得到 face=%q hat=%q", face, hat)
	}
}
