package instance

import (
	"strings"
	"testing"
)

// TestUnavailableForgeRejectedBeforeCreationOrLoaderSwitch 验证统一静态预检
// 在创建实例与切换加载器时都生效，不会先落盘一个必然失败的 Forge 1.5.1 实例。
func TestUnavailableForgeRejectedBeforeCreationOrLoaderSwitch(t *testing.T) {
	s := testService(t)
	unavailable := testConfig("不可用 Forge")
	unavailable.MCVersion = "1.5.1"
	unavailable.Loader = "forge"
	unavailable.LoaderVersion = "7.7.2.682"

	if _, err := s.CreateInstance(unavailable); err == nil || !strings.Contains(err.Error(), "没有可用的官方安装器") {
		t.Fatalf("创建不可用 Forge 应在落盘前被拒绝，实际 %v", err)
	}
	list, err := s.ListInstances()
	if err != nil || len(list.Items) != 0 {
		t.Fatalf("被预检拒绝的创建不应留下实例：err=%v items=%+v", err, list.Items)
	}

	baseConfig := testConfig("基础实例")
	baseConfig.MCVersion = "1.5.1"
	base, err := s.CreateInstance(baseConfig)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateLoader(ChangeLoaderRequest{
		InstanceID: base.ID, Loader: "forge", LoaderVersion: "7.7.2.682",
	}); err == nil || !strings.Contains(err.Error(), "没有可用的官方安装器") {
		t.Fatalf("切换加载器也应由同一预检拒绝，实际 %v", err)
	}

	batch, batchErr := s.BatchCreateInstances(BatchCreateRequest{Items: []Config{unavailable}})
	if batchErr != nil || batch.Created != 0 || batch.Failed != 1 ||
		len(batch.Items) != 1 || !strings.Contains(batch.Items[0].Message, "没有可用的官方安装器") {
		t.Fatalf("批量创建应逐项拒绝不可用目标：err=%v result=%+v", batchErr, batch)
	}

	// 1.5.2 的 FML lib/ 生命周期尚未实现，必须明确拒绝而不是安装到一半。
	fmlBlocked := unavailable
	fmlBlocked.Name = "Forge 1.5.2"
	fmlBlocked.MCVersion = "1.5.2"
	fmlBlocked.LoaderVersion = "7.8.1.738"
	if _, err := s.CreateInstance(fmlBlocked); err == nil || !strings.Contains(err.Error(), "旧版 FML lib") {
		t.Fatalf("Forge 1.5.2 应明确提示 FML lib 兼容边界，实际 %v", err)
	}

	// 1.6.1 起不依赖旧 FML lib/，预检不能误伤该边界之后的版本。
	available := unavailable
	available.Name = "可用 Forge"
	available.MCVersion = "1.6.1"
	available.LoaderVersion = "8.9.0.775"
	if _, err := validConfig(available); err != nil {
		t.Fatalf("Forge 1.6.1 不应被静态预检拒绝：%v", err)
	}
}
