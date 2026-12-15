#!/usr/bin/env python3
"""Reject mutable Docker image tags and non-immutable GitHub Action references."""
from __future__ import annotations

import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
DOCKERFILES = (ROOT / "backend/Dockerfile", ROOT / "web/Dockerfile", ROOT / "postgres/Dockerfile", ROOT / "migrate/Dockerfile", ROOT / "buildkit/Dockerfile", ROOT / "redis/Dockerfile")
COMPOSE = ROOT / "docker-compose.yml"
WORKFLOWS = (ROOT / ".github/workflows/ci.yml", ROOT / ".github/workflows/security-edge.yml")
IMAGE_PREFIXES = (
    "golang:", "gcr.io/distroless/static-debian12:", "node:",
    "ghcr.io/nginx/nginx-unprivileged:", "postgres:", 
    "nginx:", "busybox:", "moby/buildkit:", "telegramm-bot/redis:",
    "docker/buildkit-syft-scanner:", "telegramm-bot/migrate:", "telegramm-bot/buildkit:",
)
DIGEST = re.compile(r"@sha256:[0-9a-f]{64}$")
ACTION = re.compile(r"^([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)@([^\s#]+)$")
LOCAL_COMPOSE_IMAGES = {
    "telegramm-bot/postgres-db:18.7-alpine-hardened",
    "telegramm-bot/migrate:4.20.1-hardened",
    "telegramm-bot/redis:8.12.0-alpine-hardened",
}
LOCAL_WORKFLOW_IMAGES = {
    "telegramm-bot/postgres-db:18.7-alpine-hardened",
    "telegramm-bot/migrate:4.20.1-hardened",
    "telegramm-bot/buildkit:0.35.1-hardened",
    "telegramm-bot/redis:8.12.0-alpine-hardened",
}


def fail(message: str) -> None:
    print(f"Supply-chain pin check failed: {message}", file=sys.stderr)
    raise SystemExit(1)


def require_digest(reference: str, origin: str) -> None:
    if not DIGEST.search(reference):
        fail(f"{origin}: image reference is not pinned by a full sha256 digest: {reference}")


def check_dockerfiles() -> int:
    count = 0
    for path in DOCKERFILES:
        for line_no, line in enumerate(path.read_text(encoding="utf-8").splitlines(), 1):
            stripped = line.strip()
            if stripped.startswith("FROM "):
                parts = stripped.split()
                reference = parts[1]
                if reference.startswith("--platform="):
                    reference = parts[2]
                if reference == "scratch":
                    # Docker's reserved empty image is not fetched from a registry.
                    count += 1
                    continue
                require_digest(reference, f"{path.relative_to(ROOT)}:{line_no}")
                count += 1
    return count


def check_declared_images() -> int:
    count = 0
    for path in (COMPOSE, *WORKFLOWS):
        for line_no, line in enumerate(path.read_text(encoding="utf-8").splitlines(), 1):
            match = re.match(r"^\s+image:\s*['\"]?([^\s'\"]+)", line)
            if match:
                reference = match.group(1)
                if path == COMPOSE and reference in LOCAL_COMPOSE_IMAGES:
                    count += 1
                    continue
                require_digest(reference, f"{path.relative_to(ROOT)}:{line_no}")
                count += 1
    return count


def check_known_refs_in_sources() -> int:
    count = 0
    for path in (COMPOSE, *WORKFLOWS):
        for line_no, line in enumerate(path.read_text(encoding="utf-8").splitlines(), 1):
            for prefix in IMAGE_PREFIXES:
                start = 0
                while True:
                    pos = line.find(prefix, start)
                    if pos < 0:
                        break
                    tail = line[pos + len(prefix):]
                    if not tail or tail[0].isspace() or tail.startswith("//") or re.match(r"^\d{1,5}(?:[/?:]|$)", tail):
                        # Service keys and PostgreSQL connection URIs are not image refs.
                        start = pos + len(prefix)
                        continue
                    tag = re.split(r"[\s'\"\\,]", tail, maxsplit=1)[0]
                    if not tag or tag.isdigit():
                        # Ignore Compose service ports such as redis:6379.
                        start = pos + len(prefix)
                        continue
                    token = prefix + tag
                    if re.fullmatch(r"[A-Za-z0-9_.-]+:\d{1,3}(?:\.\d{1,3}){3}", token):
                        start = pos + len(prefix)
                        continue
                    if (path == COMPOSE and token in LOCAL_COMPOSE_IMAGES) or (path in WORKFLOWS and token in LOCAL_WORKFLOW_IMAGES):
                        count += 1
                    else:
                        require_digest(token, f"{path.relative_to(ROOT)}:{line_no}")
                        count += 1
                    start = pos + len(prefix) + len(token) - len(prefix)
    return count


def check_actions() -> int:
    count = 0
    for path in WORKFLOWS:
        for line_no, line in enumerate(path.read_text(encoding="utf-8").splitlines(), 1):
            match = re.search(r"\buses:\s*(.+?)\s*(?:#.*)?$", line)
            if not match:
                continue
            reference = match.group(1).strip().strip("'\"")
            parsed = ACTION.fullmatch(reference)
            if not parsed or not re.fullmatch(r"[0-9a-f]{40}", parsed.group(2)):
                fail(f"{path.relative_to(ROOT)}:{line_no}: GitHub Action must use a full 40-character commit SHA: {reference}")
            count += 1
    return count



def check_checkout_credentials() -> int:
    """Require checkout to discard its short-lived GitHub token after the step."""
    count = 0
    for path in WORKFLOWS:
        lines = path.read_text(encoding="utf-8").splitlines()
        for index, line in enumerate(lines):
            if not re.search(r"\buses:\s*actions/checkout@", line):
                continue
            block = lines[index + 1:index + 5]
            if not any(
                re.fullmatch(r"\s+persist-credentials:\s*false\s*", candidate)
                for candidate in block
            ):
                fail(
                    f"{path.relative_to(ROOT)}:{index + 1}: "
                    "actions/checkout must set persist-credentials: false"
                )
            count += 1
    if count == 0:
        fail("No actions/checkout steps were found in the CI workflows")
    return count

def main() -> None:
    dockerfiles = check_dockerfiles()
    declared = check_declared_images()
    compose_text = COMPOSE.read_text(encoding="utf-8")
    local_compose_builds = {
        "telegramm-bot/postgres-db:18.7-alpine-hardened": ("postgres", "./postgres"),
        "telegramm-bot/migrate:4.20.1-hardened": ("migrate", "./migrate"),
        "telegramm-bot/redis:8.12.0-alpine-hardened": ("redis", "./redis"),
    }
    for image, (service, context) in local_compose_builds.items():
        if image not in compose_text:
            continue
        service_match = re.search(
            rf"(?ms)^  {re.escape(service)}:\n(?P<body>.*?)(?=^  [A-Za-z0-9_-]+:\n|\Z)",
            compose_text,
        )
        if not service_match or f"context: {context}" not in service_match.group("body") or "dockerfile: Dockerfile" not in service_match.group("body"):
            fail(f"docker-compose.yml: {image} must be built from {context}/Dockerfile")
    if "FROM postgres:18.7-alpine@sha256:" not in (ROOT / "postgres/Dockerfile").read_text(encoding="utf-8"):
        fail("postgres/Dockerfile must use the pinned official PostgreSQL base image")
    workflow_text = "\n".join(path.read_text(encoding="utf-8") for path in WORKFLOWS)
    if "telegramm-bot/buildkit:0.35.1-hardened" in workflow_text:
        if "docker build --pull --file buildkit/Dockerfile" not in workflow_text:
            fail("CI must build the local BuildKit image from buildkit/Dockerfile")
        if "--driver-opt image=telegramm-bot/buildkit:0.35.1-hardened" not in workflow_text:
            fail("Buildx must use the locally rebuilt BuildKit image")
    known = check_known_refs_in_sources()
    actions = check_actions()
    checkout_steps = check_checkout_credentials()
    print(
        "Immutable references verified: "
        f"{dockerfiles} Dockerfile FROM, {declared} declared service images, "
        f"{known} workflow/Compose references, {actions} GitHub Action uses, "
        f"{checkout_steps} checkout credential policies."
    )

if __name__ == "__main__":
    main()
