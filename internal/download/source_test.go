package download

import (
	"strings"
	"testing"

	"example.com/ninevoxel/launcher/internal/source"
)

// testSourceSelector 是 download 包单测共享的来源选择器（原 source 包级默认选择器已移除）。
var testSourceSelector = source.NewSelector(source.SelectorOptions{
	ModeProvider: func() source.Mode { return source.ModeOfficial },
})

func resetSourceMode(t *testing.T) {
	t.Helper()
	testSourceSelector.SetModeProvider(func() source.Mode { return source.ModeOfficial })
	t.Cleanup(func() { testSourceSelector.SetModeProvider(func() source.Mode { return source.ModeOfficial }) })
}

func TestSourceRegistryMapsLibrariesAndAssets(t *testing.T) {
	registry := NewSourceRegistry(true)
	cases := map[string]string{
		"https://resources.download.minecraft.net/ab/abcdef0123456789abcdef0123456789abcdef01":                                                "https://bmclapi2.bangbang93.com/assets/ab/abcdef0123456789abcdef0123456789abcdef01",
		"https://libraries.minecraft.net/com/example/lib/1.0/lib-1.0.jar":                                                                     "https://bmclapi2.bangbang93.com/maven/com/example/lib/1.0/lib-1.0.jar",
		"https://maven.minecraftforge.net/net/minecraftforge/forge/1.7.10-10.13.4.1614-1.7.10/forge-1.7.10-10.13.4.1614-1.7.10-installer.jar": "https://bmclapi2.bangbang93.com/maven/net/minecraftforge/forge/1.7.10-10.13.4.1614-1.7.10/forge-1.7.10-10.13.4.1614-1.7.10-installer.jar",
		"https://maven.neoforged.net/releases/net/neoforged/neoforge/21.1.1/neoforge-21.1.1-installer.jar":                                    "https://bmclapi2.bangbang93.com/maven/net/neoforged/neoforge/21.1.1/neoforge-21.1.1-installer.jar",
		"https://maven.quiltmc.org/repository/release/org/quiltmc/quilt-loader/0.30.2/quilt-loader-0.30.2.jar":                                "https://bmclapi2.bangbang93.com/maven/org/quiltmc/quilt-loader/0.30.2/quilt-loader-0.30.2.jar",
		"https://meta.fabricmc.net/v2/versions/loader/1.21.1":                                                                                 "https://bmclapi2.bangbang93.com/fabric-meta/v2/versions/loader/1.21.1",
		"https://piston-meta.mojang.com/mc/game/version_manifest_v2.json":                                                                     "https://bmclapi2.bangbang93.com/mc/game/version_manifest_v2.json",
	}
	for official, wantMirror := range cases {
		candidates, appErr := registry.Candidates(official)
		if appErr != nil {
			t.Fatalf("%s: %v", official, appErr)
		}
		if len(candidates) != 2 || candidates[0].URL != wantMirror || candidates[0].Provider != source.ProviderBMCLAPI ||
			candidates[1].URL != official || candidates[1].Provider != source.ProviderOfficial {
			t.Fatalf("%s candidates = %+v, want mirror then official", official, candidates)
		}
	}
}

func TestSourceRegistryAutoOfficialFirstAndUnknownOnly(t *testing.T) {
	resetSourceMode(t)
	testSourceSelector.SetModeProvider(func() source.Mode { return source.ModeAuto })
	registry := NewSourceRegistryFromSelector(testSourceSelector)

	official := "https://maven.minecraftforge.net/com/example/lib.jar"
	candidates, appErr := registry.Candidates(official)
	if appErr != nil {
		t.Fatal(appErr)
	}
	if len(candidates) != 2 || candidates[0].Provider != source.ProviderOfficial || candidates[1].Provider != source.ProviderBMCLAPI {
		t.Fatalf("auto candidates = %+v", candidates)
	}

	unsupported := "https://example.invalid/lib.jar"
	candidates, appErr = registry.Candidates(unsupported)
	if appErr != nil || len(candidates) != 1 || candidates[0].URL != unsupported {
		t.Fatalf("unknown host should use official only: %+v (%v)", candidates, appErr)
	}
}

func TestSourceRegistryRejectsInvalidAndSkipsQueryMirror(t *testing.T) {
	registry := NewSourceRegistry(false)
	for _, raw := range []string{
		"",
		"http://libraries.minecraft.net/com/x.jar",
		"https://user:password@files.example.net/file.bin",
		"://bad",
	} {
		if appErr := registry.ValidateURL(raw); appErr == nil || appErr.Code != ErrorCodeSource {
			t.Fatalf("ValidateURL(%q) = %v", raw, appErr)
		}
	}
	for _, raw := range []string{
		"https://libraries.minecraft.net/com/x.jar?signature=abc",
		"https://libraries.minecraft.net/com/x.jar#frag",
		"https://resources.download.minecraft.net/aa/ABCDEF0123456789abcdef0123456789abcdef01",
		"https://resources.download.minecraft.net/ab/cdef0123456789abcdef0123456789abcdef0123",
	} {
		candidates, appErr := NewSourceRegistry(true).Candidates(raw)
		if appErr != nil {
			t.Fatal(appErr)
		}
		if len(candidates) != 1 || candidates[0].URL != strings.TrimSpace(raw) {
			t.Fatalf("unexpected mirror for %q: %+v", raw, candidates)
		}
	}
}

func TestSourceRegistryValidateAllowsNewHTTPSHosts(t *testing.T) {
	registry := NewSourceRegistry(false)
	for _, host := range []string{
		"piston-meta.mojang.com",
		"libraries.minecraft.net",
		"repo.maven.apache.org",
		"new-loader-maven.example.net",
		"bmclapi2.bangbang93.com",
	} {
		if appErr := registry.ValidateURL("https://" + host + "/path/file.bin"); appErr != nil {
			t.Fatalf("ValidateURL(%s) = %v", host, appErr)
		}
	}
}

func TestHostOfAndPathPrefixOf(t *testing.T) {
	raw := "https://libraries.minecraft.net/com/example/lib/1.0/lib-1.0.jar?signature=secret"
	if got := HostOf(raw); got != "libraries.minecraft.net" {
		t.Fatalf("HostOf = %q", got)
	}
	if got := PathPrefixOf(raw); got != "com/example" {
		t.Fatalf("PathPrefixOf = %q", got)
	}
	if got := PathPrefixOf("not a url"); got != "" {
		t.Fatalf("PathPrefixOf invalid = %q", got)
	}
}
