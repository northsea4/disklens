package macos

import (
	"os"
	"testing"
)

func TestCollectContextBasic(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	ctx := CollectContext(home)
	if ctx.RootDisk.TotalBytes == 0 {
		t.Fatalf("expected non-zero root disk total")
	}
	if ctx.RootDisk.FSType == "" {
		t.Fatalf("expected non-empty root fs type")
	}
	if len(ctx.InstalledApps) == 0 {
		t.Fatalf("expected installed apps > 0 on macOS")
	}
	t.Logf("Root: %.1f/%.1f GiB (%s), External vols: %d, Apps: %d, Container localized names: %d, FDA: %v",
		float64(ctx.RootDisk.UsedBytes)/(1<<30),
		float64(ctx.RootDisk.TotalBytes)/(1<<30),
		ctx.RootDisk.FSType,
		len(ctx.ExternalVolumes),
		len(ctx.InstalledApps),
		len(ctx.ContainerNames),
		ctx.FDA.Granted,
	)
}
