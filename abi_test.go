//go:build windows || (linux && (amd64 || arm64) && !jadeview_cgo) || (linux && amd64 && cgo)

package jadeview

import (
	"runtime"
	"strconv"
	"testing"
)

func TestABIValidation(t *testing.T) {
	good := abiInfo{ABIVersion, uint32(strconv.IntSize), 160, 120}
	if err := checkABI(good, 160, 120); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []abiInfo{
		{ABIVersion - 1, good.pointerBits, 160, 120},
		{ABIVersion, 0, 160, 120},
		{ABIVersion, good.pointerBits, 124, 120},
		{ABIVersion, good.pointerBits, 160, 88},
	} {
		if err := checkABI(bad, 160, 120); err == nil {
			t.Errorf("accepted invalid ABI %+v", bad)
		}
	}
}

func TestNativeABI(t *testing.T) {
	if err := Preload(); err != nil {
		t.Fatal(err)
	}
	version := Version()
	t.Logf("native JadeView %s / ABI %#08x", version, ABIVersion)
	want := "3.3.1.26L01"
	if runtime.GOOS == "windows" && runtime.GOARCH == "amd64" {
		want = "3.3.0.26L01" // 上游尚未提供 3.3.1 x64。
	}
	if version != want {
		t.Fatalf("unexpected native version %q, want %q", version, want)
	}
	if _, rc := GetRequestResult(RequestID(1) << 40); rc >= 0 {
		t.Fatalf("unknown request ID returned status %d", rc)
	}
	if _, rc := GetWebViewState(0); rc >= 0 {
		t.Fatalf("invalid WebView ID returned status %d", rc)
	}
}
