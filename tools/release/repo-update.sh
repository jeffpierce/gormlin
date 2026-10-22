#!/bin/sh
# Update a clean macOS source clone to one exact tag, build in a separate
# detached worktree, install the app bundle with rollback, then launch it.
set -eu

usage() {
    printf 'Usage: %s EXACT_TAG\n' "$0" >&2
    exit 2
}
[ "$#" -eq 1 ] || usage
tag=$1

repo_root=$(git rev-parse --show-toplevel 2>/dev/null) || {
    printf 'Run this script from inside a Git clone.\n' >&2
    exit 1
}
repo_root=$(CDPATH= cd -- "$repo_root" && pwd)
git -C "$repo_root" check-ref-format "refs/tags/$tag" >/dev/null 2>&1 || {
    printf 'Invalid exact tag: %s\n' "$tag" >&2
    exit 1
}
[ "$(uname -s)" = Darwin ] && [ "$(uname -m)" = arm64 ] || {
    printf 'This updater currently builds the Apple Silicon macOS app only.\n' >&2
    exit 1
}
for tool in git mktemp ditto codesign open pgrep; do
    command -v "$tool" >/dev/null 2>&1 || {
        printf 'Required update tool is missing: %s\n' "$tool" >&2
        exit 1
    }
done

origin=$(git -C "$repo_root" remote get-url origin 2>/dev/null) || {
    printf 'The clone has no origin remote.\n' >&2
    exit 1
}
[ -n "$origin" ] || {
    printf 'The origin remote is empty.\n' >&2
    exit 1
}
git_common=$(git -C "$repo_root" rev-parse --git-common-dir)
case "$git_common" in
    /*) ;;
    *) git_common="$repo_root/$git_common" ;;
esac
lock_path="$git_common/gormlin-release-update.lock"
[ ! -e "$lock_path" ] && [ ! -L "$lock_path" ] || {
    printf 'Another release update is running or the lock path already exists: %s\n' "$lock_path" >&2
    exit 1
}
mkdir "$lock_path" || {
    printf 'Could not acquire the release update lock.\n' >&2
    exit 1
}
lock_owned=true
temp_root=
worktree=
checkout_changed=false
old_ref=$(git -C "$repo_root" rev-parse --verify HEAD)
output="$repo_root/dist/Gormlin.app"
backup=
old_moved=false
new_installed=false
candidate=

rollback() {
    rollback_failed=false
    if [ "$new_installed" = true ]; then
        if pgrep -x gormlin >/dev/null 2>&1; then
            printf 'New app process is active; leaving the installed bundle intact for safety.\n' >&2
            rollback_failed=true
        elif [ -e "$output" ] || [ -L "$output" ]; then
            failed_app="$temp_root/failed-Gormlin.app"
            if mv -- "$output" "$failed_app"; then
                new_installed=false
            else
                printf 'Could not move the failed app out of place: %s\n' "$output" >&2
                rollback_failed=true
            fi
        fi
    fi
    if [ -n "$candidate" ] && [ -e "$candidate" ] && [ ! -L "$candidate" ]; then
        rm -rf -- "$candidate"
    fi
    if [ "$old_moved" = true ] && [ ! -e "$output" ] && [ -n "$backup" ]; then
        if mv -- "$backup" "$output"; then
            old_moved=false
        else
            printf 'Could not restore previous app bundle from %s\n' "$backup" >&2
            rollback_failed=true
        fi
    fi
    if [ "$checkout_changed" = true ]; then
        if git -C "$repo_root" switch --detach "$old_ref"; then
            checkout_changed=false
        else
            printf 'Could not restore source checkout to %s\n' "$old_ref" >&2
            rollback_failed=true
        fi
    fi
    [ "$rollback_failed" = false ]
}

cleanup() {
    status=$?
    trap - EXIT
    if [ "$status" -ne 0 ]; then
        rollback || status=1
    fi
    if [ -n "$worktree" ] && [ -d "$worktree" ]; then
        git -C "$repo_root" worktree remove --force "$worktree" >/dev/null 2>&1 || {
            printf 'Temporary build worktree remains at %s\n' "$worktree" >&2
            status=1
        }
    fi
    if [ -n "$temp_root" ] && [ -d "$temp_root" ]; then
        rmdir "$temp_root" 2>/dev/null || {
            printf 'Temporary update data retained at %s\n' "$temp_root" >&2
        }
    fi
    if [ "$lock_owned" = true ]; then
        rmdir "$lock_path" 2>/dev/null || {
            printf 'Could not remove update lock directory: %s\n' "$lock_path" >&2
            status=1
        }
    fi
    exit "$status"
}
trap cleanup EXIT

status=$(git -C "$repo_root" status --porcelain --untracked-files=all)
[ -z "$status" ] || {
    printf 'Refusing update: the source clone has tracked or untracked changes.\n' >&2
    exit 1
}
pgrep -x gormlin >/dev/null 2>&1 && {
    printf 'Quit Gormlin before updating so its app bundle can be replaced safely.\n' >&2
    exit 1
}
[ ! -L "$repo_root/dist" ] || {
    printf 'Refusing linked dist directory: %s\n' "$repo_root/dist" >&2
    exit 1
}
[ ! -L "$output" ] || {
    printf 'Refusing linked app bundle: %s\n' "$output" >&2
    exit 1
}

printf 'Fetching exact tag %s\n' "$tag"
git -C "$repo_root" fetch --no-tags origin "refs/tags/$tag"
target_ref=$(git -C "$repo_root" rev-parse --verify 'FETCH_HEAD^{commit}')
[ -n "$target_ref" ] || {
    printf 'Fetched tag did not resolve to a commit.\n' >&2
    exit 1
}
[ "$target_ref" != "$old_ref" ] || {
    printf 'The exact tag already matches the checked-out commit.\n'
    exit 0
}

temp_root=$(mktemp -d "${TMPDIR:-/tmp}/gormlin-repo-update.XXXXXX")
worktree="$temp_root/source"
git -C "$repo_root" worktree add --detach "$worktree" "$target_ref"
[ -x "$worktree/tools/build-macos.sh" ] || {
    printf 'Selected tag does not contain tools/build-macos.sh.\n' >&2
    exit 1
}
printf 'Building tag %s in a detached temporary worktree\n' "$tag"
(
    cd "$worktree"
    ./tools/build-macos.sh
)
built_app="$worktree/dist/Gormlin.app"
[ -d "$built_app" ] && [ ! -L "$built_app" ] || {
    printf 'Build completed without the expected app bundle: %s\n' "$built_app" >&2
    exit 1
}
codesign --verify --deep --strict "$built_app"

mkdir -p "$repo_root/dist"
candidate="$repo_root/dist/.Gormlin-update.$$.app"
[ ! -e "$candidate" ] && [ ! -L "$candidate" ] || {
    printf 'Refusing existing update staging path: %s\n' "$candidate" >&2
    exit 1
}
ditto "$built_app" "$candidate"
codesign --verify --deep --strict "$candidate"

if [ -e "$output" ]; then
    backup="$repo_root/dist/Gormlin.previous.$(date -u '+%Y%m%dT%H%M%SZ').$$.app"
    [ ! -e "$backup" ] && [ ! -L "$backup" ] || {
        printf 'Refusing existing backup path: %s\n' "$backup" >&2
        exit 1
    }
    mv -- "$output" "$backup"
    old_moved=true
fi
if ! mv -- "$candidate" "$output"; then
    printf 'Could not install staged app bundle.\n' >&2
    exit 1
fi
new_installed=true

git -C "$repo_root" switch --detach "$target_ref"
checkout_changed=true
printf 'Launching updated app bundle\n'
open "$output"
launched=false
attempt=0
while [ "$attempt" -lt 15 ]; do
    if pgrep -x gormlin >/dev/null 2>&1; then
        launched=true
        break
    fi
    sleep 1
    attempt=$((attempt + 1))
done
[ "$launched" = true ] || {
    printf 'The app process did not appear after launch; rolling back source and app bundle.\n' >&2
    exit 1
}
new_installed=false
old_moved=false
checkout_changed=false
printf 'Updated clone to tag %s (%s); previous app retained at %s\n' \
    "$tag" "$target_ref" "${backup:-none}"
