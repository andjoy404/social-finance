#!/usr/bin/env python3
"""Verify the single unified docker-compose.yml keeps RustFS root, API, and worker
identities separate and enforces production deployment security invariants."""

from copy import deepcopy
import json
import os
from pathlib import Path
import re
import subprocess


ROOT = Path(__file__).resolve().parents[2]
PLACEHOLDERS = {
    "DB_NAME": "compose_audit_db",
    "DB_USER": "compose-audit-db-user",
    "DB_PASSWORD": "compose-audit-db-secret",
    "JWT_SECRET": "compose-audit-jwt-secret-0123456789abcdef",
    "BACKUP_SIGNING_KEY": "compose-audit-signing-key-fedcba9876543210",
    "BOOTSTRAP_EMAIL": "compose-audit@example.invalid",
    "BOOTSTRAP_PASSWORD": "compose-audit-bootstrap-secret",
    "RUSTFS_ROOT_ACCESS_KEY": "compose-audit-root",
    "RUSTFS_ROOT_SECRET_KEY": "compose-audit-root-secret",
    "RUSTFS_API_ACCESS_KEY": "compose-audit-api",
    "RUSTFS_API_SECRET_KEY": "compose-audit-api-secret",
    "RUSTFS_BACKUP_ACCESS_KEY": "compose-audit-backup",
    "RUSTFS_BACKUP_SECRET_KEY": "compose-audit-backup-secret",
    "FCM_CREDENTIALS_FILE": "/tmp/fcm-placeholder.json",
    "FCM_PROJECT_ID": "social-finance-urena",
    "PUBLIC_BASE_URL": "https://api.example.invalid",
    "SCOPED_RT_IDS": "11111111-1111-1111-1111-111111111111",
}

REQUIRED_SECRET_KEYS = (
    "DB_NAME",
    "DB_USER",
    "DB_PASSWORD",
    "JWT_SECRET",
    "BACKUP_SIGNING_KEY",
    "RUSTFS_ROOT_ACCESS_KEY",
    "RUSTFS_ROOT_SECRET_KEY",
    "RUSTFS_API_ACCESS_KEY",
    "RUSTFS_API_SECRET_KEY",
    "RUSTFS_BACKUP_ACCESS_KEY",
    "RUSTFS_BACKUP_SECRET_KEY",
    "FCM_CREDENTIALS_FILE",
    "FCM_PROJECT_ID",
    "PUBLIC_BASE_URL",
    "SCOPED_RT_IDS",
)

EXPECTED_DOCKERFILES = {
    "backend": "Dockerfile",
    "rustfs-init": "Dockerfile",
    "backup-worker": "Dockerfile.worker",
    "migrate": "Dockerfile.migrate",
    "frontend": "Dockerfile",
}


def fail(message: str) -> None:
    raise AssertionError(message)


def service_env(config: dict, service: str) -> dict:
    values = config["services"][service]["environment"]
    if isinstance(values, list):
        return dict(value.split("=", 1) for value in values)
    return values


def validate(config: dict) -> None:
    services = config["services"]

    # 1. Credential separation between RustFS root, API (sf-api), and backup-worker (sf-backup).
    root = service_env(config, "rustfs")
    api = service_env(config, "backend")
    worker = service_env(config, "backup-worker")
    initializer = service_env(config, "rustfs-init")

    root_key = root["RUSTFS_ACCESS_KEY"]
    root_secret = root["RUSTFS_SECRET_KEY"]
    api_key, api_secret = api["RUSTFS_ACCESS_KEY"], api["RUSTFS_SECRET_KEY"]
    worker_key, worker_secret = worker["RUSTFS_ACCESS_KEY"], worker["RUSTFS_SECRET_KEY"]

    if not all((root_key, root_secret, api_key, api_secret, worker_key, worker_secret)):
        fail("RustFS root/API/worker credentials must be required and non-empty")
    if root_key in (api_key, worker_key) or root_secret in (api_secret, worker_secret):
        fail("API and worker must not receive RustFS root credentials")
    if api_key == worker_key or api_secret == worker_secret:
        fail("API and backup worker must use distinct RustFS identities")
    if initializer["RUSTFS_ACCESS_KEY"] != root_key or initializer["RUSTFS_SECRET_KEY"] != root_secret:
        fail("Only the RustFS service and one-shot initializer may receive root credentials")

    # 2. Pinned immutable RustFS digest.
    image = services["rustfs"]["image"]
    if not re.fullmatch(r"rustfs/rustfs@sha256:[0-9a-f]{64}", image):
        fail("RustFS image must be pinned by immutable digest")

    # 3. No exposed PostgreSQL or RustFS host ports.
    if services["postgres"].get("ports"):
        fail("postgres service must NOT expose host ports")
    if services["rustfs"].get("ports"):
        fail("rustfs service must NOT expose host ports")

    # 4. Production Dockerfiles only; zero Dockerfile.dev and zero source bind mounts.
    for svc_name, expected_df in EXPECTED_DOCKERFILES.items():
        if svc_name not in services:
            fail(f"Required service {svc_name!r} missing from docker-compose.yml")
        dockerfile = services[svc_name].get("build", {}).get("dockerfile", "")
        if dockerfile != expected_df or "dev" in dockerfile.lower():
            fail(
                f"Service {svc_name} must use production Dockerfile {expected_df!r}, got {dockerfile!r}"
            )
    for svc_name, svc in services.items():
        for vol in svc.get("volumes") or []:
            target = vol.get("target", "") if isinstance(vol, dict) else str(vol)
            if target == "/app" or ":/app" in str(vol):
                fail(f"Service {svc_name} must NOT bind-mount source code to /app")

    # 5. Explicit migration profile & restart policy.
    migrate_svc = services["migrate"]
    if "migrate" not in (migrate_svc.get("profiles") or []):
        fail("migrate service must be gated behind the explicit 'migrate' profile")
    if migrate_svc.get("restart") != "no":
        fail("migrate service must set restart: 'no'")

    # 6. Healthchecks and mandatory signing key.
    if not services["backend"].get("healthcheck"):
        fail("backend service must define a healthcheck")
    if not services["backup-worker"].get("healthcheck"):
        fail("backup-worker service must define a meaningful healthcheck")
    if not api.get("BACKUP_SIGNING_KEY") or not worker.get("BACKUP_SIGNING_KEY"):
        fail("backend and backup-worker must require BACKUP_SIGNING_KEY")


def assert_rejected(config: dict, message: str) -> None:
    try:
        validate(config)
    except AssertionError:
        return
    fail(message)


def parse_compose(filename: str, extra_profiles: tuple[str, ...] = ("migrate",), overrides: dict | None = None) -> dict:
    env = os.environ.copy()
    for key in list(env.keys()):
        if key.startswith("TEST_"):
            env.pop(key, None)
    env.update(PLACEHOLDERS)
    if overrides is not None:
        for k, v in overrides.items():
            if v is None:
                env.pop(k, None)
            else:
                env[k] = v
    env["COMPOSE_DISABLE_ENV_FILE"] = "1"
    cmd = ["docker", "compose", "-f", filename, "--env-file", "/dev/null"]
    for prof in extra_profiles:
        cmd.extend(["--profile", prof])
    cmd.extend(["config", "--format", "json"])
    result = subprocess.run(
        cmd,
        cwd=ROOT,
        env=env,
        check=True,
        capture_output=True,
        text=True,
    )
    return json.loads(result.stdout)


def assert_missing_secret_fails(filename: str, secret_key: str) -> None:
    try:
        parse_compose(filename, overrides={secret_key: None})
    except subprocess.CalledProcessError:
        return
    fail(f"{filename} allowed missing required variable {secret_key} without failing")


def main() -> None:
    # 0. Ensure there is only one unified root Compose manifest (docker-compose.yml).
    root_compose_files = sorted(p.name for p in ROOT.glob("docker-compose*.yml"))
    if root_compose_files != ["docker-compose.yml"]:
        fail(f"Expected only ['docker-compose.yml'] at repo root, found {root_compose_files}")

    # 1. Verify unified docker-compose.yml parses cleanly and satisfies all security invariants.
    config = parse_compose("docker-compose.yml")
    validate(config)

    # 2. Verify every required secret/config variable fails closed when omitted.
    for key in REQUIRED_SECRET_KEYS:
        assert_missing_secret_fails("docker-compose.yml", key)

    # 3. Negative policy checks on mutated configs.
    bad_root_reuse = deepcopy(config)
    bad_root_reuse["services"]["backend"]["environment"]["RUSTFS_ACCESS_KEY"] = (
        service_env(config, "rustfs")["RUSTFS_ACCESS_KEY"]
    )
    assert_rejected(bad_root_reuse, "credential isolation check accepted root-key reuse")

    bad_shared_identity = deepcopy(config)
    bad_shared_identity["services"]["backup-worker"]["environment"]["RUSTFS_ACCESS_KEY"] = (
        service_env(config, "backend")["RUSTFS_ACCESS_KEY"]
    )
    assert_rejected(
        bad_shared_identity,
        "credential isolation check accepted a shared API/worker identity",
    )

    bad_image = deepcopy(config)
    bad_image["services"]["rustfs"]["image"] = "rustfs/rustfs:latest"
    assert_rejected(bad_image, "image pin check accepted the mutable latest tag")

    bad_pg_port = deepcopy(config)
    bad_pg_port["services"]["postgres"]["ports"] = [{"published": "5432", "target": 5432}]
    assert_rejected(bad_pg_port, "security check accepted exposed postgres port")

    bad_rustfs_port = deepcopy(config)
    bad_rustfs_port["services"]["rustfs"]["ports"] = [{"published": "9000", "target": 9000}]
    assert_rejected(bad_rustfs_port, "security check accepted exposed rustfs port")

    bad_dev_df = deepcopy(config)
    bad_dev_df["services"]["backend"]["build"]["dockerfile"] = "Dockerfile.dev"
    assert_rejected(bad_dev_df, "security check accepted Dockerfile.dev")

    print("Unified docker-compose.yml credential separation, secret enforcement, and production security checks passed.")


if __name__ == "__main__":
    main()
