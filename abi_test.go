//go:build windows || (linux && (amd64 || arm64) && !jadeview_cgo) || (linux && amd64 && cgo)

package jadeview

import (
	"runtime"
	"strconv"
	"testing"
)

func TestABIValidation(t *testing.T) {
	good := abiInfo{ABIVersion, uint32(strconv.IntSize), 160, 128}
	if err := checkABI(good, 160, 128); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []abiInfo{
		{ABIVersion - 1, good.pointerBits, 160, 128},
		{ABIVersion, 0, 160, 128},
		{ABIVersion, good.pointerBits, 124, 128},
		{ABIVersion, good.pointerBits, 160, 88},
	} {
		if err := checkABI(bad, 160, 128); err == nil {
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
	want := "3.0.0-beta.6.26K02"
	if runtime.GOOS == "windows" {
		want = "3.0.0.26K03"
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
