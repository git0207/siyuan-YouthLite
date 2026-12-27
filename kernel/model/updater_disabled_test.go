package model

import (
	"errors"
	"testing"

	"github.com/siyuan-note/siyuan/kernel/conf"
)

func TestOfficialUpdateDisabled(t *testing.T) {
	if conf.NewSystem().DownloadInstallPkg {
		t.Fatal("expected DownloadInstallPkg default to be false")
	}
	CheckUpdate(true)
	checkDownloadInstallPkg(true)
	RefreshCheckJob6H()
	if err := DownloadUpdate("99.0.0"); !errors.Is(err, errUpdatePackageUnavailable) {
		t.Fatalf("expected errUpdatePackageUnavailable, got %v", err)
	}
	if got := getNewVerInstallPkgPath(false); got != "" {
		t.Fatalf("expected empty install pkg path, got %q", got)
	}
}
