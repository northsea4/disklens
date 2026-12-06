package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/northsea4/disklens/internal/config"
	"github.com/northsea4/disklens/internal/dossier"
	"github.com/northsea4/disklens/internal/macos"
	"github.com/northsea4/disklens/internal/snapshot"
)

func TestStatusFailsOnCorruptedFindingsJSON(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.yaml")
	dataDir := filepath.Join(tmp, "data")

	if err := config.Save(cfgPath, config.DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	if _, err := snapshot.Save(dataDir, &snapshot.Snapshot{
		ID:     "2026-12-06T12-00-00",
		System: macos.SystemContext{HomeDir: tmp},
	}, 5); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dossier.FindingsPath(dataDir), []byte("{corrupt"), 0o644); err != nil {
		t.Fatal(err)
	}

	origCfg, origData := flagConfig, flagDataDir
	defer func() {
		flagConfig, flagDataDir = origCfg, origData
	}()
	flagConfig = cfgPath
	flagDataDir = dataDir

	cmd := newStatusCmd(tmp)
	if err := cmd.RunE(cmd, nil); err == nil {
		t.Fatalf("expected status command to return error on corrupted findings.json")
	}
}
