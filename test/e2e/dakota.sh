#!/usr/bin/env bash
# Run test/e2e's Go tests inside the native Dakota environment.
#
# Usage: test/e2e/dakota.sh [go test flags...]
#   e.g. test/e2e/dakota.sh -v -run '^TestApplicationStartsInDryRun$'
#
# Every E2E test that needs a display runs here, never on the host:
# `make e2e`, `make e2e-atspi`, and `make screenshots` all call this script.
# What GTK, Libadwaita, and the accessibility tree do depends on the release
# Bluefin ships, so the tests run on that release, in the pinned Dakota
# image from dakota-image.sh, under a private headless Mutter
# (wayland_session.sh) and a private D-Bus session, with:
#   - the checkout mounted at its own host path, so every absolute path a
#     Makefile target hands in (build directory, schema directory, coverage
#     directory, artifact directories) means the same thing inside;
#   - /usr/share/chairlift masked by an empty tmpfs, so the image's packaged
#     configuration never outranks a test fixture;
#   - /proc/cmdline masked, so a composefs host's kernel arguments never make
#     the bootc reader look for deployments the container does not have;
#   - /usr/libexec/bootc-update-stage replaced by /usr/bin/false, so the
#     image's real stage helper is never what a fixture's update run reaches;
#   - an empty private /var/run (the unbooted image has none), so the fixed
#     system Docker socket path is absent unless a scenario's stub plants one;
#   - the host's Go toolchain mounted read-only, with its module and build
#     caches shared;
#   - a venv from test/e2e/requirements-atspi.txt (created on first use);
#   - no host session bus, display, Wayland socket, or runtime directory.
#
# CHAIRLIFT_DAKOTA_IMAGE overrides the image for a local experiment only;
# dakota-image.sh rejects an override in CI.
#
# The image is trusted with a writable checkout and Go caches. Release
# binaries are built by goreleaser in a separate job from a fresh checkout
# whose actions/setup-go step sets cache: false, so a Go build or module cache
# written inside the image is never restored into that build. The only output
# that leaves a Dakota run for the repository is release-screenshots.yml's
# PNGs, which land through a reviewed pull request.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
source "$ROOT/test/e2e/dakota-image.sh"
CACHE="${XDG_CACHE_HOME:-$HOME/.cache}"
REQUIREMENTS="$ROOT/test/e2e/requirements-atspi.txt"
GOROOT="$(go env GOROOT)"
GOMODCACHE="$(go env GOMODCACHE)"
GOCACHE="$(go env GOCACHE)"
mkdir -p "$CACHE" "$GOMODCACHE" "$GOCACHE"

command -v podman >/dev/null || { echo "podman is required" >&2; exit 1; }

REQ_HASH="$(sha256sum "$REQUIREMENTS" | cut -d' ' -f1)"

CONTAINER_GOROOT="$GOROOT"
if [ "${CHAIRLIFT_DOCKER_INTEGRATION:-}" = 1 ]; then
    # The live install owns its entire Homebrew prefix, including Cellar.
    CONTAINER_GOROOT=/opt/chairlift-go
fi
MOUNTS=(
    -v "$ROOT:$ROOT"
    -v "$CACHE:$CACHE"
    -v "$GOMODCACHE:$GOMODCACHE"
    -v "$GOCACHE:$GOCACHE"
    -v "$GOROOT:$CONTAINER_GOROOT:ro"
)
ENVIRONMENT=(
    -e HOME=/tmp/home
    -e PATH="$CONTAINER_GOROOT/bin:/usr/bin:/usr/sbin" -e GOROOT="$CONTAINER_GOROOT"
    -e GOMODCACHE="$GOMODCACHE" -e GOCACHE="$GOCACHE"
    -e GOTOOLCHAIN=local
    -e CHAIRLIFT_REQUIRE_ATSPI=1
)
# Directories and settings a Makefile target hands in. A directory outside the
# checkout is mounted at its own path, so the absolute path stays valid; a
# path handed in under two names (GOCOVERDIR and E2E_COVERDIR) is mounted once.
MOUNTED=()
for name in CHAIRLIFT_E2E_BUILD_DIR CHAIRLIFT_SCHEMA_DIR CHAIRLIFT_WALKTHROUGH_DIR \
    CHAIRLIFT_ATSPI_OUT GOCOVERDIR E2E_COVERDIR; do
    value="${!name:-}"
    [ -n "$value" ] || continue
    case "$value" in
        "$ROOT"|"$ROOT"/*) ;;
        *)
            mkdir -p "$value"
            seen=0
            for m in "${MOUNTED[@]+"${MOUNTED[@]}"}"; do
                if [ "$m" = "$value" ]; then seen=1; fi
            done
            if [ "$seen" = 0 ]; then
                MOUNTS+=(-v "$value:$value")
                MOUNTED+=("$value")
            fi
            ;;
    esac
    ENVIRONMENT+=(-e "$name=$value")
done
for name in CHAIRLIFT_ATSPI_TAGS CHAIRLIFT_ATSPI_KNOWN_ISSUES CHAIRLIFT_REQUIRE_CORE; do
    [ -n "${!name:-}" ] && ENVIRONMENT+=(-e "$name=${!name}")
done

# The live Docker gate runs the pinned image unchanged, with real PolicyKit:
# the checkout's fixed helper installs Docker from verified Homebrew bottles
# over the container's network, exactly as on a user's machine.
# --privileged is permitted ONLY inside rootless Podman: it removes the outer
# container's seccomp/cgroup restrictions without acquiring host root powers.
if [ "${CHAIRLIFT_DOCKER_INTEGRATION:-}" = 1 ]; then
    [ "$(podman info --format '{{.Host.Security.Rootless}}')" = true ] || {
        echo "Docker integration requires rootless Podman; refusing privileged host-root container" >&2
        exit 1
    }
    IMAGE_PYTHON="$(podman run --rm --pull=missing "$IMAGE" python3 --version)"
    VENV_KEY="$(printf '%s\n%s\n' "$IMAGE_PYTHON" "$REQ_HASH" | sha256sum | cut -c1-16)"
    VENV="$CACHE/chairlift-atspi-venv-$VENV_KEY"
    if ! podman run --rm --pull=missing --userns=keep-id --security-opt label=disable \
        -v "$CACHE:$CACHE:ro" "$IMAGE" test -x "$VENV/bin/python"; then
        rm -rf "$VENV.partial"
        podman run --rm --pull=missing --userns=keep-id --security-opt label=disable \
            --tmpfs /tmp:rw,mode=1777 -e HOME=/tmp \
            -v "$CACHE:$CACHE" -v "$ROOT:$ROOT:ro" "$IMAGE" \
            sh -c "python3 -m venv --system-site-packages '$VENV.partial' && '$VENV.partial/bin/python' -m pip install -q --require-hashes -r '$REQUIREMENTS'" \
            || { rm -rf "$VENV.partial"; exit 1; }
        rm -rf "$VENV"
        mv -T "$VENV.partial" "$VENV"
    fi
    MOUNTS+=(
        -v "$ROOT:/opt/chairlift-checkout"
        -v "$GOMODCACHE:/opt/chairlift-gomodcache"
        -v "$GOCACHE:/opt/chairlift-gocache"
        -v "$VENV:/opt/chairlift-atspi-venv:ro"
    )
    ENVIRONMENT+=(
        -e GOMODCACHE=/opt/chairlift-gomodcache -e GOCACHE=/opt/chairlift-gocache
        -e CHAIRLIFT_ATSPI_PYTHON=/opt/chairlift-atspi-venv/bin/python
    )
    NAME="chairlift-docker-e2e-$$"
    cleanup_docker() {
        status=$?
        if [ "$status" -ne 0 ]; then
            podman exec --user 0 "$NAME" journalctl -b --unit docker.service --unit docker.socket --no-pager || true
        fi
        podman rm --force "$NAME" >/dev/null 2>&1 || true
    }
    trap cleanup_docker EXIT
    podman run --detach --name "$NAME" --pull=missing --userns=keep-id --user 0 \
        --privileged --systemd=always --tmpfs /tmp:rw,mode=1777 \
        --mount type=bind,source=/dev/null,destination=/proc/cmdline,ro \
        --mount type=bind,source=/usr/bin/false,destination=/usr/libexec/bootc-update-stage,ro \
        --tmpfs /usr/share/chairlift:ro,notmpcopyup \
        "${MOUNTS[@]}" "${ENVIRONMENT[@]}" -e CHAIRLIFT_DOCKER_INTEGRATION=1 \
        -w /opt/chairlift-checkout "$IMAGE" /usr/lib/systemd/systemd --unit=basic.target
    podman exec --user 0 "$NAME" bash /opt/chairlift-checkout/test/e2e/docker_fixture.sh "$(id -u)" "$(id -g)" "$ROOT"
    podman exec --user "$(id -u):$(id -g)" --workdir "$ROOT" "${ENVIRONMENT[@]}" \
        -e XDG_RUNTIME_DIR=/tmp/chairlift-docker-runtime -e CHAIRLIFT_DOCKER_INTEGRATION=1 "$NAME" \
        "$CONTAINER_GOROOT/bin/go" test "$@" ./test/e2e
    podman exec --user 0 "$NAME" bash /opt/chairlift-checkout/test/e2e/docker_fixture.sh "$(id -u)" "$(id -g)" "$ROOT" verify
    exit $?
fi

WORKERS="${CHAIRLIFT_ATSPI_WORKERS:-1}"
if [ "$WORKERS" -gt 1 ] 2>/dev/null; then
    VENV="$(podman run --rm --pull=missing --cap-drop=ALL --security-opt label=disable \
        --tmpfs /tmp:rw,mode=1777 -e HOME=/tmp \
        -v "$CACHE:$CACHE" -v "$ROOT:$ROOT:ro" \
        -e CHAIRLIFT_CACHE="$CACHE" \
        -e CHAIRLIFT_REQUIREMENTS="$REQUIREMENTS" \
        -e CHAIRLIFT_REQ_HASH="$REQ_HASH" \
        "$IMAGE" \
        sh -c '
            set -eu
            IMAGE_PYTHON="$(python3 --version)"
            VENV_KEY="$(printf "%s\n%s\n" "$IMAGE_PYTHON" "$CHAIRLIFT_REQ_HASH" | sha256sum | cut -c1-16)"
            VENV="$CHAIRLIFT_CACHE/chairlift-atspi-venv-$VENV_KEY"
            if [ ! -x "$VENV/bin/python" ]; then
                rm -rf "$VENV.partial"
                python3 -m venv --system-site-packages "$VENV.partial" \
                    && "$VENV.partial/bin/python" -m pip install -q --require-hashes -r "$CHAIRLIFT_REQUIREMENTS" \
                    || { rm -rf "$VENV.partial"; exit 1; }
                rm -rf "$VENV"
                mv -T "$VENV.partial" "$VENV"
            fi
            printf "%s" "$VENV"
        ')"

    PIDS=()
    for ((i = 0; i < WORKERS; i++)); do
        WORKER_ENV=(
            -e CHAIRLIFT_ATSPI_PYTHON="$VENV/bin/python"
            -e CHAIRLIFT_ATSPI_WORKER_INDEX="$i"
            -e CHAIRLIFT_ATSPI_WORKER_COUNT="$WORKERS"
        )
        if [ -n "${CHAIRLIFT_ATSPI_OUT:-}" ]; then
            mkdir -p "$CHAIRLIFT_ATSPI_OUT/worker-$i"
            WORKER_ENV+=(-e CHAIRLIFT_ATSPI_OUT="$CHAIRLIFT_ATSPI_OUT/worker-$i")
        fi
        podman run --rm --pull=missing --cap-drop=ALL --security-opt label=disable \
            --tmpfs /tmp:rw,mode=1777 \
            --tmpfs /var/run:rw,mode=1777 \
            --mount type=bind,source=/dev/null,destination=/proc/cmdline,ro \
            --mount type=bind,source=/usr/bin/false,destination=/usr/libexec/bootc-update-stage,ro \
            --tmpfs /usr/share/chairlift:ro,notmpcopyup \
            "${MOUNTS[@]}" "${ENVIRONMENT[@]}" "${WORKER_ENV[@]}" \
            -w "$ROOT" "$IMAGE" \
            sh -c 'mkdir -p "$HOME" && exec go test "$@" ./test/e2e' sh "$@" &
        PIDS+=($!)
    done
    status=0
    for pid in "${PIDS[@]}"; do
        wait "$pid" || status=1
    done
    exit "$status"
fi

exec podman run --rm --pull=missing --cap-drop=ALL --security-opt label=disable \
    --tmpfs /tmp:rw,mode=1777 \
    --tmpfs /var/run:rw,mode=1777 \
    --mount type=bind,source=/dev/null,destination=/proc/cmdline,ro \
    --mount type=bind,source=/usr/bin/false,destination=/usr/libexec/bootc-update-stage,ro \
    --tmpfs /usr/share/chairlift:ro,notmpcopyup \
    "${MOUNTS[@]}" "${ENVIRONMENT[@]}" \
    -e CHAIRLIFT_CACHE="$CACHE" \
    -e CHAIRLIFT_REQUIREMENTS="$REQUIREMENTS" \
    -e CHAIRLIFT_REQ_HASH="$REQ_HASH" \
    -w "$ROOT" "$IMAGE" \
    sh -c '
        set -eu
        IMAGE_PYTHON="$(python3 --version)"
        VENV_KEY="$(printf "%s\n%s\n" "$IMAGE_PYTHON" "$CHAIRLIFT_REQ_HASH" | sha256sum | cut -c1-16)"
        VENV="$CHAIRLIFT_CACHE/chairlift-atspi-venv-$VENV_KEY"
        if [ ! -x "$VENV/bin/python" ]; then
            rm -rf "$VENV.partial"
            HOME=/tmp python3 -m venv --system-site-packages "$VENV.partial" \
                && HOME=/tmp "$VENV.partial/bin/python" -m pip install -q --require-hashes -r "$CHAIRLIFT_REQUIREMENTS" \
                || { rm -rf "$VENV.partial"; exit 1; }
            rm -rf "$VENV"
            mv -T "$VENV.partial" "$VENV"
        fi
        export CHAIRLIFT_ATSPI_PYTHON="$VENV/bin/python"
        mkdir -p "$HOME"
        exec go test "$@" ./test/e2e
    ' sh "$@"
