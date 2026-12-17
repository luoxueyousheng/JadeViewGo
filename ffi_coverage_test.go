package jadeview

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// This checks that native lookups match the header, not behavior or exported Go names.
// The documented adapters for C-only lifetimes are asserted explicitly.
func TestV3HeaderCoverage(t *testing.T) {
	header, err := os.ReadFile("include/JadeView.h")
	if err != nil {
		t.Fatal(err)
	}
	decl := regexp.MustCompile(`\bJADEVIEW_CALL\s+([a-zA-Z_]\w*)\s*\(`)
	// Only JadeView lookups; platform helpers also resolve Win32 DLL exports.
	bindings := regexp.MustCompile(`(?:\bnp\("|Dlsym\(handle,\s*"|\bd\.NewProc\(")([a-zA-Z_]\w*)"`)
	declared := map[string]bool{}
	for _, m := range decl.FindAllSubmatch(header, -1) {
		declared[string(m[1])] = true
	}
	seen := map[string]bool{}
	files, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".go") || strings.HasSuffix(f.Name(), "_test.go") {
			continue
		}
		b, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range bindings.FindAllSubmatch(b, -1) {
			name := string(m[1])
			seen[name] = true
			if !declared[name] {
				t.Errorf("%s binds %q, which is not declared in JadeView.h", f.Name(), name)
			}
		}
	}
	var missing []string
	for name := range declared {
		if !seen[name] {
			missing = append(missing, name)
		}
	}
	slices.Sort(missing)
	// Both are covered by a copied Go TypedEvent with GC ownership; Clone makes an independent copy.
	// The request-based reload_webview supersedes the bool-only reload_webview_window.
	if !seen["reload_webview"] || !slices.Equal(missing, []string{"event_clone", "event_free", "reload_webview_window"}) {
		t.Fatalf("unexpected unbound ABI: %v", missing)
	}
}
