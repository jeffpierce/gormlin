package providerhost

// What these checks protect, from the 2026-09-21 ruling in
// contracts/catalog/provider-native-enrollment.v1.md: a wrapper is never the
// pinned value, a path an operator pointed at is validated exactly like a
// searched one, and a resolved path that differs from an already prepared
// executable is still an explicit qualification hold rather than a silent swap
// beneath active operations. The Codex install is built here on disk, so the
// search runs against real files rather than a stubbed filesystem.

import (
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// fakeCodexInstall writes an npm-shaped install and returns the wrapper path and
// the path a correct resolution pins.
func fakeCodexInstall(t *testing.T) (wrapper, pinned string) {
	t.Helper()
	if runtime.GOOS != "windows" {
		t.Skip("the npm wrapper shape checked here is the Windows one")
	}
	root := t.TempDir()
	binary := filepath.Join(root, "node_modules", "@openai", "codex", "bin")
	if err := os.MkdirAll(binary, 0o755); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(binary, "codex.js")
	native := filepath.Join(binary, "codex-x86_64-pc-windows-msvc.exe")
	for _, file := range []string{script, native} {
		if err := os.WriteFile(file, []byte("fake\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	wrapper = filepath.Join(root, "codex.cmd")
	body := "@ECHO off\r\nendLocal & \"%_prog%\"  \"%dp0%\\node_modules\\@openai\\codex\\bin\\codex.js\" %*\r\n"
	if err := os.WriteFile(wrapper, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return wrapper, native
}

func TestPinnableCodexPathResolvesWrapperToNativeBinary(t *testing.T) {
	wrapper, native := fakeCodexInstall(t)
	resolved, ok := ResolveCodexExecutablePath(wrapper)
	if !ok || resolved != native {
		t.Fatalf("wrapper resolved to %q (ok=%v), want %q", resolved, ok, native)
	}
	if _, ok = ResolveCodexExecutablePath(filepath.Join(filepath.Dir(wrapper), "absent.exe")); ok {
		t.Fatal("a path that is not a file was reported pinnable")
	}
	if _, ok = ResolveCodexExecutablePath("codex.exe"); ok {
		t.Fatal("a relative path was reported pinnable")
	}
}

func TestCodexAppBundleExecutableUsesContentsResources(t *testing.T) {
	app := filepath.Join(t.TempDir(), "Codex.app")
	executable := filepath.Join(app, "Contents", "Resources", "codex")
	if err := os.MkdirAll(filepath.Dir(executable), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(executable, []byte("fixture"), 0o755); err != nil {
		t.Fatal(err)
	}
	resolved, ok := codexAppBundleExecutable(app)
	if !ok || resolved != executable {
		t.Fatalf("bundle resolved to %q (ok=%v), want %q", resolved, ok, executable)
	}
	if _, ok := codexAppBundleExecutable(filepath.Dir(app)); ok {
		t.Fatal("a non-app directory was treated as a Codex bundle")
	}
}

// nativeAdmin is an EnrollmentAdmin with only what the executable decision
// reads: the prepared executable and a logger.
func nativeAdmin(prepared string) *EnrollmentAdmin {
	resources := &Resources{}
	if prepared != "" {
		resources.native = &nativeResourceOwner{bundle: &nativeResourceBundle{executable: prepared}}
	}
	return &EnrollmentAdmin{resources: resources, log: slog.New(slog.DiscardHandler)}
}

func TestEnrollmentResolvesSelectedInstallationIndependentlyOfPreparedProcess(t *testing.T) {
	wrapper, native := fakeCodexInstall(t)
	route := enrollmentRoute{native: true}
	request := seam.ProviderEnrollment{CommandID: "command-native", RouteInstanceID: "route", NativeExecutable: wrapper}

	// The selected wrapper resolves to a concrete executable for this launch.
	pinned, err := nativeAdmin("").enrollmentNativeExecutable(route, request)
	if err != nil || pinned != native {
		t.Fatalf("pinned %q err %v, want %q", pinned, err, native)
	}

	// The same resolved path as an already prepared bundle is not a mismatch.
	if pinned, err = nativeAdmin(native).enrollmentNativeExecutable(route, request); err != nil || pinned != native {
		t.Fatalf("prepared host refused its own executable: %q %v", pinned, err)
	}

	// Another process's captured executable does not pin future enrollments.
	other := filepath.Join(t.TempDir(), "codex.exe")
	if err = os.WriteFile(other, []byte("fake\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if pinned, err = nativeAdmin(other).enrollmentNativeExecutable(route, request); err != nil || pinned != native {
		t.Fatalf("existing process blocked selected installation: %q %v", pinned, err)
	}

	// A non-native route pins nothing at all.
	if pinned, err = nativeAdmin("").enrollmentNativeExecutable(enrollmentRoute{}, request); err != nil || pinned != "" {
		t.Fatalf("an HTTP route resolved an executable: %q %v", pinned, err)
	}
}
