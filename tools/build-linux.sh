#!/bin/sh
# Build a portable Linux x86_64 directory from a disposable source snapshot.
set -eu

source_root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd -P)
pin_tool="$source_root/tools/cef/pin.mjs"
pin() { node "$pin_tool" get "$@"; }
if [ "$(uname -s)" != Linux ] || [ "$(uname -m)" != x86_64 ]; then
    printf 'build-linux.sh requires Linux x86_64 (native WSL2 is supported)\n' >&2
    exit 1
fi
for tool in gcc g++ pkg-config curl tar sha1sum sha256sum node npm; do
    if ! command -v "$tool" >/dev/null 2>&1; then
        printf 'Required Linux build tool is missing: %s\n' "$tool" >&2
        exit 1
    fi
done
cef_platform='linux-x64'
cef_artifact=$(pin "$cef_platform" artifact)
cef_cache_salt=$(node "$pin_tool" cache-salt "$cef_platform")
cef_version=$(pin cefVersion)
if ! pkg-config --exists x11 xext glib-2.0; then
    printf 'Linux CEF requires X11 and GLib development files (libx11-dev, libxext-dev and libglib2.0-dev).\n' >&2
    exit 1
fi

go_bin=${GORMLIN_LINUX_GO:-$HOME/.cache/gormlin-linux-prep/toolchains/go1.26.0/bin/go}
if [ ! -x "$go_bin" ]; then
    go_bin=$(command -v go || true)
fi
if [ -z "$go_bin" ] || [ ! -x "$go_bin" ]; then
    printf 'Go 1.26.0 is required; install it under the task-specific WSL cache or set GORMLIN_LINUX_GO\n' >&2
    exit 1
fi
go_version=$("$go_bin" version)
case "$go_version" in
    'go version go1.26.'*) ;;
    *) printf 'Expected Go 1.26.x, found: %s\n' "$go_version" >&2; exit 1 ;;
esac
printf 'Go toolchain: %s (%s)\n' "$go_bin" "$go_version"

home_root=$(CDPATH= cd -- "$HOME" && pwd -P)
cache_root="$home_root/.cache"
if [ -L "$cache_root" ]; then
    printf 'Refusing symlinked Linux task cache: %s\n' "$cache_root" >&2
    exit 1
fi
mkdir -p "$cache_root"
workspace=$(mktemp -d "$cache_root/gormlin-linux-build-$(date -u '+%Y%m%dT%H%M%SZ')-XXXXXX")
case "$workspace" in
    "$cache_root"/gormlin-linux-build-*) ;;
    *) printf 'Refusing unexpected build workspace path: %s\n' "$workspace" >&2; exit 1 ;;
esac
snapshot="$workspace/source"
mkdir -p "$snapshot"
if [ -L "$workspace" ] || [ ! -d "$workspace" ] || \
   [ "$(CDPATH= cd -- "$workspace" && pwd -P)" != "$workspace" ] || \
   [ -L "$snapshot" ] || [ "$(CDPATH= cd -- "$snapshot" && pwd -P)" != "$snapshot" ]; then
    printf 'Refusing non-physical Linux source snapshot path: %s\n' "$snapshot" >&2
    exit 1
fi
printf 'Source snapshot: %s\n' "$snapshot"
tar -C "$source_root" \
    --exclude='./.git' --exclude='./.local-history' --exclude='./.tmp' --exclude='./dist' \
    --exclude='./frontend/node_modules' --exclude='./node_modules' \
    --exclude='./third_party' --exclude='./internal/assets/dist' \
    -cf - . | tar -C "$snapshot" -xf -
mkdir "$snapshot/third_party"
cef_snapshot=$(node "$snapshot/tools/cef/pin.mjs" sdk-cache-path "$cef_platform")
if [ -L "$cache_root" ] || [ -L "$workspace" ] || [ -L "$snapshot" ] || \
   [ -L "$snapshot/third_party" ] || [ ! -d "$snapshot/third_party" ] || \
   [ "$(CDPATH= cd -- "$snapshot/third_party" && pwd -P)" != "$snapshot/third_party" ] || \
   [ "$(CDPATH= cd -- "$snapshot" && pwd -P)" != "$snapshot" ]; then
    printf 'Refusing snapshot third_party outside physical task workspace: %s\n' "$snapshot/third_party" >&2
    exit 1
fi

# WSL worktrees carry a Windows-form .git pointer that Linux Git cannot parse.
# Prefer native Git when available; otherwise use Windows Git only to read the
# original identity, then let the shared helper consume a snapshot manifest.
. "$snapshot/tools/build-source-identity.sh"
source_git_root=$(git -C "$source_root" rev-parse --show-toplevel 2>/dev/null || true)
if [ "$source_git_root" = "$source_root" ]; then
    set_build_source_identity "$source_root"
elif command -v git.exe >/dev/null 2>&1 && command -v wslpath >/dev/null 2>&1; then
    source_win_root=$(wslpath -w "$source_root")
    source_commit=$(git.exe -C "$source_win_root" rev-parse HEAD | tr -d '\r')
    source_description=$(git.exe -C "$source_win_root" describe --always --dirty | tr -d '\r')
    case "$source_description" in *-dirty) source_dirty=true ;; *) source_dirty=false ;; esac
    printf 'source_commit=%s\nsource_dirty=%s\n' "$source_commit" "$source_dirty" \
        > "$snapshot/MAC-SOURCE-MANIFEST.txt"
    set_build_source_identity "$snapshot"
else
    set_build_source_identity "$source_root"
fi
source_version=$build_version
source_commit=$build_commit
if [ "$source_version" = unknown ] || [ "$source_commit" = unknown ]; then
    printf 'Could not capture source identity from the owned checkout\n' >&2
    exit 1
fi
printf 'Source identity: version=%s commit=%s\n' "$source_version" "$source_commit"

selected_files() {
    package=$1
    (cd "$snapshot" && GOOS=linux GOARCH=amd64 CGO_ENABLED=1 \
        "$go_bin" list -mod=readonly \
        -f '{{join .GoFiles " "}} {{join .CgoFiles " "}}' "$package")
}
shell_files=$(selected_files ./internal/shell)
cef_files=$(selected_files ./internal/browser/cef)
main_files=$(selected_files ./cmd/gormlin)
case " $shell_files " in *' shell_other.go '*)
    printf 'Linux selects the unsupported shell stub; refusing a headless package.\n' >&2
    exit 2 ;;
esac
case " $shell_files " in *' cef_shell_views.go '*) ;;
    *) printf 'Linux CEF Views shell wrapper is not selected by Go.\n' >&2; exit 2 ;;
esac
case " $cef_files " in *' host_linux.go '*) ;;
    *) printf 'Linux CEF host is not selected by Go.\n' >&2; exit 2 ;;
esac
case " $main_files " in *' platform_entry_linux.go '*) ;;
    *) printf 'Linux CEF main-thread entry is not selected by Go.\n' >&2; exit 2 ;;
esac
printf 'Linux source selection: shell=%s cef-host=%s main=%s\n' \
    "$shell_files" "$cef_files" "$main_files"

sh "$snapshot/tools/fetch-cef-linux.sh"
printf 'Building frontend assets\n'
(cd "$snapshot/frontend" && npm ci && npm run build)
if [ ! -s "$snapshot/frontend/dist/index.html" ] || \
   [ -z "$(find "$snapshot/frontend/dist/assets" -type f -size +0c -print -quit 2>/dev/null)" ]; then
    printf 'Frontend build did not produce the full application asset bundle\n' >&2
    exit 1
fi
mkdir -p "$snapshot/internal/assets/dist"
cp -a "$snapshot/frontend/dist/." "$snapshot/internal/assets/dist/"

package="$workspace/package/Gormlin"
mkdir -p "$package/cef"
cp -a "$cef_snapshot/Release/." "$package/cef/"
cp -a "$cef_snapshot/Resources/." "$package/cef/"
cef_build=$(cat "$cef_snapshot/.pin")
if [ "$cef_build" != "$cef_artifact" ]; then
    printf 'CEF SDK pin does not match tools/cef/pin.json: %s\n' "$cef_snapshot/.pin" >&2
    exit 1
fi
mkdir -p "$package/licenses/cef"
cp -p "$snapshot/LICENSE" "$package/LICENSE.txt"
cp -p "$cef_snapshot/LICENSE.txt" "$package/licenses/cef/LICENSE.txt"
cp -p "$cef_snapshot/CREDITS.html" "$package/licenses/cef/CREDITS.html"
node "$snapshot/tools/cef/pin.mjs" verify-sdk "$cef_platform" "$cef_snapshot"
node - "$snapshot/tools/cef/pin.json" "$cef_platform" "$package/runtime-manifest.json" <<'NODE'
const fs = require('node:fs');
const path = require('node:path');
const crypto = require('node:crypto');
const [pinPath, platform, output] = process.argv.slice(2);
const pin = JSON.parse(fs.readFileSync(pinPath, 'utf8'));
const p = pin.platforms[platform];
const manifest = {
  schema: 1,
  platform,
  cefVersion: pin.cefVersion,
  chromiumVersion: pin.chromiumVersion,
  cefApiVersion: pin.apiVersion,
  cefArtifact: p.artifact,
  archiveSha256: p.checksums.sha256,
  qualification: pin.qualification.status,
  notices: [
    { path: 'LICENSE.txt', sha256: crypto.createHash('sha256').update(fs.readFileSync(path.join(path.dirname(output), 'LICENSE.txt'))).digest('hex') },
    { path: 'licenses/cef/LICENSE.txt', sha256: p.notices.license.sha256 },
    { path: 'licenses/cef/CREDITS.html', sha256: p.notices.credits.sha256 }
  ]
};
fs.writeFileSync(output, JSON.stringify(manifest, null, 2) + '\n');
NODE
build_time=$(date -u '+%Y-%m-%dT%H:%M:%SZ')
ldflags="-s -w -X github.com/jeffpierce/gormlin/internal/assets.BuildVersion=$source_version -X github.com/jeffpierce/gormlin/internal/assets.BuildTime=$build_time -X github.com/jeffpierce/gormlin/internal/assets.BuildCommit=$source_commit -X github.com/jeffpierce/gormlin/internal/assets.CEFBuild=$cef_build"
printf 'Building native linux/amd64 CEF binary\n'
# Go splits CGO_CFLAGS honoring quotes only around a whole field, so quote the
# entire -I argument; -I"path" passes literal quote characters to the compiler.
cgo_cflags="\"-I$cef_snapshot\" -D$cef_cache_salt ${CGO_CFLAGS:-}"
(cd "$snapshot" && CGO_CFLAGS="$cgo_cflags" CGO_ENABLED=1 "$go_bin" build -trimpath -ldflags "$ldflags" -o "$package/gormlin" ./cmd/gormlin)
chmod 755 "$package/gormlin"
printf 'Built portable directory: %s with CEF %s (%s)\n' "$package" "$cef_version" "$cef_build"
