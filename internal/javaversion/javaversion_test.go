package javaversion

import "testing"

func TestParseMajorString(t *testing.T) {
	cases := []struct {
		input string
		want  int
		ok    bool
	}{
		{"1.8.0_401", 8, true},
		{"17.0.9", 17, true},
		{"21", 21, true},
		{"21.0.1+12-LTS-29", 21, true},
		{"1.1.0", 1, true},
		{"", 0, false},
		{"unknown", 0, false},
	}
	for _, tc := range cases {
		got, ok := ParseMajorString(tc.input)
		if got != tc.want || ok != tc.ok {
			t.Errorf("ParseMajorString(%q) = (%d, %v)，期望 (%d, %v)", tc.input, got, ok, tc.want, tc.ok)
		}
	}
}

func TestParseOutputPrefersQuotedVersion(t *testing.T) {
	output := "openjdk version \"17.0.9\" 2023-10-17\nOpenJDK Runtime Environment (build 21.0.1+12-LTS-29)\n"
	result, ok := Parse(output)
	if !ok {
		t.Fatal("应解析成功")
	}
	if result.Major != 17 || result.Full != "17.0.9" {
		t.Fatalf("结果 = %+v，期望主版本 17 / 全版本 17.0.9", result)
	}
}

func TestParseOutputFallsBackToBuildLine(t *testing.T) {
	output := "OpenJDK Runtime Environment (build 21.0.1+12-LTS-29)\n"
	result, ok := Parse(output)
	if !ok || result.Major != 21 {
		t.Fatalf("结果 = %+v, ok=%v，期望主版本 21", result, ok)
	}
}

func TestParseOutputUnknown(t *testing.T) {
	if _, ok := Parse("no version information here"); ok {
		t.Fatal("无法识别的输出不应解析成功")
	}
}
