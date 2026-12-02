# Sourced by tools/build-macos.sh and tools/build-linux.sh before npm ci.
# npm ci deletes the contents of frontend/node_modules and follows a symbolic
# link into its target, so a node_modules (or frontend) linked from outside the
# checkout would lose another checkout's modules (gormlin_bugs:576).
#
# frontend_modules_guard <checkout root> sets frontend_npm_ci to "run" (real
# directory, missing, or linked inside the checkout: npm ci as always) or
# "skip" (linked outside and GORMLIN_LINKED_NODE_MODULES=1: build with the
# linked modules as they are). Linked outside without that opt-in, it prints an
# ERROR naming the link and its target and exits 1 before npm ci runs. A
# frontend linked outside the checkout (or a dangling frontend link) is refused
# even with the opt-in and even without node_modules: npm run build would write
# generated wire types and dist into the other place.
frontend_modules_guard() {
    frontend_npm_ci=run
    guard_checkout=$1
    if ! guard_root=$(CDPATH= cd -- "$guard_checkout" && pwd -P); then
        printf 'ERROR build.frontend.node_modules_guard: cannot resolve checkout=%s\n' "$guard_checkout" >&2
        exit 1
    fi
    guard_link="$guard_checkout/frontend"
    guard_real=
    if guard_real=$(CDPATH= cd -- "$guard_link" 2>/dev/null && pwd -P); then
        case "$guard_real/" in "$guard_root"/*) guard_real= ;; esac
    elif [ -L "$guard_link" ]; then
        guard_real="unresolved"
    else
        guard_real=
    fi
    if [ -n "$guard_real" ]; then
        guard_target=$(readlink -- "$guard_link" 2>/dev/null || printf '%s' "$guard_real")
        printf 'ERROR build.frontend.node_modules_guard: refusing the frontend build link=%s target=%s real_target=%s checkout=%s cause="npm ci and npm run build would delete and write files outside this checkout through the frontend link" fix="remove the link and build from a checkout whose frontend is its own directory"\n' \
            "$guard_link" "$guard_target" "$guard_real" "$guard_root" >&2
        exit 1
    fi
    guard_modules="$guard_checkout/frontend/node_modules"
    if [ ! -e "$guard_modules" ] && [ ! -L "$guard_modules" ]; then
        return 0
    fi
    for guard_link in "$guard_modules"; do
        if guard_real=$(CDPATH= cd -- "$guard_link" 2>/dev/null && pwd -P); then
            case "$guard_real/" in "$guard_root"/*) continue ;; esac
        else
            guard_real="unresolved"
        fi
        guard_target=$(readlink -- "$guard_link" 2>/dev/null || printf '%s' "$guard_real")
        if [ "${GORMLIN_LINKED_NODE_MODULES:-}" = 1 ]; then
            printf 'INFO build.frontend.node_modules_guard: GORMLIN_LINKED_NODE_MODULES=1: skipping npm ci, building with the linked modules as they are link=%s target=%s real_target=%s checkout=%s\n' \
                "$guard_link" "$guard_target" "$guard_real" "$guard_root"
            frontend_npm_ci=skip
            return 0
        fi
        printf 'ERROR build.frontend.node_modules_guard: refusing npm ci link=%s target=%s real_target=%s checkout=%s cause="npm ci deletes the contents of node_modules through a symbolic link, so it would delete files outside this checkout" fix="remove the link or set GORMLIN_LINKED_NODE_MODULES=1 to build with the linked modules and skip npm ci"\n' \
            "$guard_link" "$guard_target" "$guard_real" "$guard_root" >&2
        exit 1
    done
    return 0
}
