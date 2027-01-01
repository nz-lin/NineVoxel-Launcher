package instance

import (
	"testing"

	"example.com/ninevoxel/launcher/internal/launch"
)

// TestSubservicesConstructIndependently 验证各子域服务可以用显式依赖独立构造并工作。
//
// W4 把实例子域拆成五个服务后，子服务不依赖 InstanceService 壳即可单独 New；
// 这里用临时数据根与假依赖覆盖每个子域的一条主路径。
func TestSubservicesConstructIndependently(t *testing.T) {
	// catalog：独立构造后列举空目录。
	catalog := NewCatalogService(Deps{})
	catalog.backend.root = t.TempDir()
	listed, err := catalog.ListInstances()
	if err != nil {
		t.Fatalf("独立构造的目录服务列举实例失败：%v", err)
	}
	if len(listed.Items) != 0 {
		t.Fatalf("新数据根不应有实例：%+v", listed.Items)
	}

	// trash：独立构造后回收站为空。
	trash := NewTrashService(Deps{})
	trash.backend.root = t.TempDir()
	trashItems, err := trash.ListInstanceTrash()
	if err != nil {
		t.Fatalf("独立构造的回收站服务列举失败：%v", err)
	}
	if len(trashItems.Items) != 0 {
		t.Fatalf("新数据根回收站应为空：%+v", trashItems)
	}

	// installer：注入假 Java 就绪解析器，不依赖 launch 模块即可完成预检。
	want := launch.JavaReadiness{Ready: true, Message: "假依赖已就绪"}
	installer := NewInstallService(Deps{
		JavaReadiness: func(instanceID string) (launch.JavaReadiness, *launch.Error) {
			if instanceID != "demo" {
				t.Fatalf("解析了意外实例 %q", instanceID)
			}
			return want, nil
		},
	})
	got, err := installer.CheckLaunchJava(JavaReadinessRequest{InstanceID: "demo"})
	if err != nil || !got.Ready || got.Message != want.Message {
		t.Fatalf("假依赖注入结果不符：%+v err=%v", got, err)
	}

	// playStats：独立构造后空记录直接忽略，不触碰数据库。
	stats := NewPlayStatsService(Deps{})
	if err := stats.RecordPlaySession(launch.PlaySessionRecord{}); err != nil {
		t.Fatalf("空游玩记录应被忽略：%v", err)
	}

	// batch：独立构造后无需壳即可完成入参校验（空请求被拒绝）。
	batch := NewBatchService(Deps{})
	batch.backend.root = t.TempDir()
	if _, err := batch.BatchUpdateInstances(BatchUpdateRequest{}); err == nil {
		t.Fatal("空批量更新应被校验拒绝")
	}
}

// TestFacadeForwardsToSubservices 验证 InstanceService 绑定壳只做转发。
func TestFacadeForwardsToSubservices(t *testing.T) {
	svc := New(Deps{})
	svc.backend.root = t.TempDir()
	listed, err := svc.ListInstances()
	if err != nil {
		t.Fatalf("绑定壳转发失败：%v", err)
	}
	if len(listed.Items) != 0 {
		t.Fatalf("新数据根不应有实例：%+v", listed.Items)
	}
	if svc.catalog == nil || svc.installer == nil || svc.trash == nil || svc.playStats == nil || svc.batch == nil {
		t.Fatal("绑定壳必须装配全部五个子域服务")
	}
	if svc.catalog.backend != svc.backend || svc.batch.backend != svc.backend {
		t.Fatal("各子域服务必须共享同一个实例后端")
	}
	if err := svc.ServiceShutdown(); err != nil {
		t.Fatalf("关闭失败：%v", err)
	}
}
