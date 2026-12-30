package instance

import (
	"testing"

	"example.com/ninevoxel/launcher/internal/launch"
)

func TestLWJGL2Arm64ModeRoundTripsAndValidates(t *testing.T) {
	s := testService(t)
	redirectLaunchDataRoot(t, s)

	item, err := s.CreateInstance(testConfig("LWJGL2 ARM 模式往返"))
	if err != nil {
		t.Fatal(err)
	}
	if item.LWJGL2Arm64Mode != launch.LWJGL2Arm64FollowGlobal && item.LWJGL2Arm64Mode != "" {
		t.Fatalf("默认 LWJGL2Arm64Mode = %q，期望跟随全局", item.LWJGL2Arm64Mode)
	}

	updated := item.Config
	updated.LWJGL2Arm64Mode = launch.LWJGL2Arm64Off
	if _, err := s.UpdateInstance(UpdateRequest{InstanceID: item.ID, Config: updated}); err != nil {
		t.Fatalf("保存 off 失败：%v", err)
	}
	cfg, err := ResolveLaunchConfig(item.ID)
	if err != nil {
		t.Fatalf("ResolveLaunchConfig 失败：%v", err)
	}
	if cfg.LWJGL2Arm64Mode != launch.LWJGL2Arm64Off {
		t.Fatalf("回读 LWJGL2Arm64Mode = %q，期望 off", cfg.LWJGL2Arm64Mode)
	}

	// 非法值应被后端配置校验拒绝。
	bad := updated
	bad.LWJGL2Arm64Mode = launch.LWJGL2Arm64Mode("bogus")
	if _, err := s.UpdateInstance(UpdateRequest{InstanceID: item.ID, Config: bad}); err == nil {
		t.Fatal("非法 LWJGL2Arm64Mode 不应通过校验")
	}
}
