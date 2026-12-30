package settings

import "testing"

func TestLWJGL2Arm64ModeSettingSchema(t *testing.T) {
	if got := Defaults()[KeyLaunchLWJGL2Arm64Mode]; got != "auto" {
		t.Fatalf("默认值 = %v，期望 auto", got)
	}
	for _, valid := range []string{"auto", "on", "off"} {
		if err := ValidateChange(KeyLaunchLWJGL2Arm64Mode, valid); err != nil {
			t.Errorf("合法值 %q 被拒绝: %v", valid, err)
		}
	}
	for _, invalid := range []any{"force", "enabled", "", true, 1} {
		if err := ValidateChange(KeyLaunchLWJGL2Arm64Mode, invalid); err == nil {
			t.Errorf("非法值 %v 未被拒绝", invalid)
		}
	}
}
