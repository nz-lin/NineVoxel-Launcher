package content

import "testing"

func TestChooseCompatibleVersionPrefersReleaseOverNewerPreview(t *testing.T) {
	versions := []modrinthVersion{
		{ID: "beta-newer", VersionNumber: "2.0.0-beta.1", VersionType: "beta", Files: []modrinthFile{{URL: "https://cdn.modrinth.com/beta.jar"}}},
		{ID: "alpha-newest", VersionNumber: "2.0.0-alpha.1", VersionType: "alpha", Files: []modrinthFile{{URL: "https://cdn.modrinth.com/alpha.jar"}}},
		{ID: "release-older", VersionNumber: "1.9.0", VersionType: "release", Files: []modrinthFile{{URL: "https://cdn.modrinth.com/release.jar"}}},
	}
	got, ok := chooseCompatibleVersion(versions)
	if !ok || got.ID != "release-older" {
		t.Fatalf("expected release-older to be selected, got %+v ok=%v", got, ok)
	}
}

func TestChooseCompatibleVersionFallsBackWhenNoRelease(t *testing.T) {
	versions := []modrinthVersion{
		{ID: "beta-1", VersionType: "beta", Files: []modrinthFile{{URL: "https://cdn.modrinth.com/beta.jar"}}},
		{ID: "beta-2", VersionType: "beta"},
	}
	got, ok := chooseCompatibleVersion(versions)
	if !ok || got.ID != "beta-1" {
		t.Fatalf("expected fallback to first downloadable preview, got %+v ok=%v", got, ok)
	}
	if _, ok := chooseCompatibleVersion([]modrinthVersion{{ID: "empty", VersionType: "release"}}); ok {
		t.Fatal("expected false when no version has files")
	}
}
