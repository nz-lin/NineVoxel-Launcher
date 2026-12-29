package source

import (
	"context"
	"testing"
	"time"
)

func TestLocateMappingMatrix(t *testing.T) {
	cases := map[string]string{
		"https://resources.download.minecraft.net/ab/abcdef0123456789abcdef0123456789abcdef01":                    "https://bmclapi2.bangbang93.com/assets/ab/abcdef0123456789abcdef0123456789abcdef01",
		"https://libraries.minecraft.net/com/example/lib/1.0/lib-1.0.jar":                                           "https://bmclapi2.bangbang93.com/maven/com/example/lib/1.0/lib-1.0.jar",
		"https://maven.minecraftforge.net/net/minecraftforge/forge/1.7.10-10.13.4.1614-1.7.10/forge-installer.jar": "https://bmclapi2.bangbang93.com/maven/net/minecraftforge/forge/1.7.10-10.13.4.1614-1.7.10/forge-installer.jar",
		"https://files.minecraftforge.net/maven/net/minecraftforge/forge/a.jar":                                      "https://bmclapi2.bangbang93.com/maven/net/minecraftforge/forge/a.jar",
		"https://maven.fabricmc.net/net/fabricmc/fabric-loader/a.jar":                                                "https://bmclapi2.bangbang93.com/maven/net/fabricmc/fabric-loader/a.jar",
		"https://maven.neoforged.net/releases/net/neoforged/neoforge/a.jar":                                          "https://bmclapi2.bangbang93.com/maven/net/neoforged/neoforge/a.jar",
		"https://maven.quiltmc.org/repository/release/org/quiltmc/a.jar":                                             "https://bmclapi2.bangbang93.com/maven/org/quiltmc/a.jar",
		"https://meta.fabricmc.net/v2/versions/loader/1.21.1":                                                       "https://bmclapi2.bangbang93.com/fabric-meta/v2/versions/loader/1.21.1",
		"https://meta.quiltmc.org/v3/versions/loader":                                                               "https://bmclapi2.bangbang93.com/quilt-meta/v3/versions/loader",
		"https://piston-meta.mojang.com/mc/game/version_manifest_v2.json":                                           "https://bmclapi2.bangbang93.com/mc/game/version_manifest_v2.json",
		"https://piston-data.mojang.com/v1/objects/abc/client.jar":                                                  "https://bmclapi2.bangbang93.com/v1/objects/abc/client.jar",
		"https://launcher.mojang.com/v1/objects/a.jar":                                                              "https://bmclapi2.bangbang93.com/v1/objects/a.jar",
		"https://launchermeta.mojang.com/mc/game/version_manifest.json":                                             "https://bmclapi2.bangbang93.com/mc/game/version_manifest.json",
	}
	for official, mirror := range cases {
		got := Locate(official, ModeBMCLAPI)
		if len(got) != 2 || got[0].Provider != ProviderBMCLAPI || got[0].URL != mirror ||
			got[1].Provider != ProviderOfficial || got[1].URL != official {
			t.Fatalf("Locate(%q) = %+v, want mirror %q then official", official, got, mirror)
		}
		officialOnly := Locate(official, ModeOfficial)
		if len(officialOnly) != 1 || officialOnly[0].Provider != ProviderOfficial || officialOnly[0].URL != official {
			t.Fatalf("official mode Locate(%q) = %+v", official, officialOnly)
		}
		auto := Locate(official, ModeAuto)
		if len(auto) != 2 || auto[0].Provider != ProviderOfficial || auto[1].Provider != ProviderBMCLAPI {
			t.Fatalf("auto mode Locate(%q) = %+v", official, auto)
		}
	}
}

func TestLocateRejectsUnsafeAndUnmapped(t *testing.T) {
	for _, raw := range []string{
		"http://libraries.minecraft.net/a.jar",
		"https://user:pass@libraries.minecraft.net/a.jar",
		"https://libraries.minecraft.net/a.jar?token=1",
		"https://libraries.minecraft.net/a.jar#frag",
		"https://example.invalid/a.jar",
		"https://maven.neoforged.net/snapshots/a.jar",
		"https://files.minecraftforge.net/net/minecraftforge/forge/promotions_slim.json",
		"https://resources.download.minecraft.net/aa/AAbdef0123456789abcdef0123456789abcdef01",
		"https://resources.download.minecraft.net/ab/short",
	} {
		got := Locate(raw, ModeBMCLAPI)
		if len(got) != 1 || got[0].Provider != ProviderOfficial || got[0].URL != raw {
			t.Fatalf("unsafe/unmapped Locate(%q) = %+v", raw, got)
		}
	}
	if got := Locate("   ", ModeAuto); got != nil {
		t.Fatalf("empty Locate = %+v", got)
	}
}

func TestSelectorAutoHealthOrderAndReset(t *testing.T) {
	now := time.Unix(100, 0)
	mode := ModeAuto
	selector := NewSelector(SelectorOptions{
		ModeProvider:    func() Mode { return mode },
		Now:             func() time.Time { return now },
		BMCLAPIInterval: -1,
	})
	locations := Locate("https://maven.minecraftforge.net/a.jar", mode)
	ordered := selector.Order(locations, CategoryFile)
	if ordered[0].Provider != ProviderOfficial {
		t.Fatalf("healthy auto should prefer official: %+v", ordered)
	}
	selector.MarkFailure(ProviderOfficial, CategoryFile, 0)
	ordered = selector.Order(locations, CategoryFile)
	if ordered[0].Provider != ProviderBMCLAPI {
		t.Fatalf("cooled official should defer to BMCLAPI: %+v", ordered)
	}
	now = now.Add(2*time.Minute + time.Second)
	ordered = selector.Order(locations, CategoryFile)
	if ordered[0].Provider != ProviderOfficial {
		t.Fatalf("cooldown expiry should restore official first: %+v", ordered)
	}
	selector.MarkFailure(ProviderOfficial, CategoryFile, 0)
	selector.MarkSuccess(ProviderOfficial, CategoryFile)
	ordered = selector.Order(locations, CategoryFile)
	if ordered[0].Provider != ProviderOfficial {
		t.Fatalf("success should clear cooldown: %+v", ordered)
	}
	mode = ModeOfficial
	if ordered := selector.Order(locations, CategoryFile); len(ordered) != 1 || ordered[0].Provider != ProviderOfficial {
		t.Fatalf("official mode must not include mirror: %+v", ordered)
	}
	selector.Reset()
}

func TestParseRetryAfterAndThrottle(t *testing.T) {
	now := time.Unix(1000, 0)
	if got := ParseRetryAfter("5", now); got != 5*time.Second {
		t.Fatalf("seconds Retry-After = %v", got)
	}
	if got := ParseRetryAfter(now.Add(10*time.Second).UTC().Format("Mon, 02 Jan 2006 15:04:05 GMT"), now); got != 10*time.Second {
		t.Fatalf("date Retry-After = %v", got)
	}
	if got := ParseRetryAfter("invalid", now); got != 0 {
		t.Fatalf("invalid Retry-After = %v", got)
	}
	selector := NewSelector(SelectorOptions{BMCLAPIInterval: 5 * time.Millisecond})
	start := time.Now()
	if err := selector.Wait(context.Background(), ProviderBMCLAPI); err != nil {
		t.Fatal(err)
	}
	if err := selector.Wait(context.Background(), ProviderBMCLAPI); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed < 4*time.Millisecond {
		t.Fatalf("BMCLAPI throttle did not delay second request: %v", elapsed)
	}
}
