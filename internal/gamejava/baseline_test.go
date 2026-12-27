package gamejava

import "testing"

func TestLegacyBaselineForRelease(t *testing.T) {
	cases := []struct {
		version string
		want    int
	}{
		{"1.4.7", 8},
		{"1.5.2", 8},
		{"1.6.4", 8},
		{"1.7.10", 8},
		{"1.8.9", 8},
		{"1.12.2", 8},
		{"1.16.5", 8},
		{"1.17", 0},
		{"1.20.1", 0},
		{"26.4.1", 0},
		{"1.7.10-forge-10.13.4.1614-1.7.10", 0},
		{"1.7.10-pre4", 0},
		{"no-java", 0},
		{"", 0},
	}
	for _, testCase := range cases {
		if got := LegacyBaselineForRelease(testCase.version); got != testCase.want {
			t.Errorf("LegacyBaselineForRelease(%q) = %d，期望 %d", testCase.version, got, testCase.want)
		}
	}
}
