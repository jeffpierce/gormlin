#!/usr/bin/env python3
"""Render an unpublished npm wrapper from explicit per-target metadata."""
import argparse
import json
import re
import shutil
from pathlib import Path
from windows_release import copy_runtime_helpers

ROOT = Path(__file__).resolve().parents[2]
SOURCES = ROOT / "tools" / "release" / "npm"
REQUIRED_TARGETS = {"windows-x64", "macos-arm64", "linux-x64"}
SEMVER = re.compile(r"^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--name", required=True, help="Exact npm package name")
    parser.add_argument("--version", required=True)
    parser.add_argument("--targets", type=Path, required=True, help="JSON target map with exact URLs and SHA256 values")
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    if not SEMVER.fullmatch(args.version):
        parser.error("--version must be explicit SemVer")
    if not re.fullmatch(r"@[a-z0-9][a-z0-9._-]*/[a-z0-9][a-z0-9._-]*|[a-z0-9][a-z0-9._-]*", args.name):
        parser.error("--name must be a valid exact npm package name")
    source = json.loads(args.targets.read_text(encoding="utf-8"))
    targets = source.get("targets", {})
    if not REQUIRED_TARGETS.issubset(targets):
        parser.error(f"target map must explicitly include {sorted(REQUIRED_TARGETS)}")
    for key, target in targets.items():
        if target.get("status") == "unsupported":
            if not target.get("reason", "").strip():
                parser.error(f"unsupported target {key} needs a reason")
            continue
        if target.get("status") != "supported":
            parser.error(f"target {key} must be explicitly supported or unsupported")
        for field in ("version", "buildVersion", "artifactUrl", "sha256", "format", "executable"):
            if not str(target.get(field, "")).strip():
                parser.error(f"supported target {key} requires {field}")
        if not target["artifactUrl"].startswith("https://") or not re.fullmatch(r"[a-fA-F0-9]{64}", target["sha256"]):
            parser.error(f"supported target {key} requires exact HTTPS URL and 64-digit SHA256")
        if not SEMVER.fullmatch(target["version"]):
            parser.error(f"supported target {key} requires a SemVer runtime version")
        executable = Path(target["executable"])
        if executable.is_absolute() or ".." in executable.parts:
            parser.error(f"supported target {key} has an unsafe executable path")
        if target["format"] not in {"zip", "tar.gz"}:
            parser.error(f"unsupported archive format for {key}: {target['format']}")
        if key == "windows-x64" and (target["format"] != "zip" or target["executable"] != "gormlin.exe"):
            parser.error("windows-x64 must use a ZIP with executable gormlin.exe")
        if key in {"macos-arm64", "linux-x64"} and target["format"] != "tar.gz":
            parser.error(f"{key} must use a tar.gz runtime archive")
    output = args.output.resolve()
    if output.exists() and any(output.iterdir()):
        parser.error(f"refusing to overwrite non-empty output: {output}")
    output.mkdir(parents=True, exist_ok=True)
    for name in ("install.js", "bin-gormlin.js", "windows-runtime.js"):
        shutil.copy2(SOURCES / name, output / name)
    helpers = copy_runtime_helpers(output)
    shutil.copy2(ROOT / "tools" / "release" / "README.md", output / "README.md")
    manifest = {"schema": 1, "package": args.name, "version": args.version, "targets": targets}
    (output / "targets.json").write_text(json.dumps(manifest, indent=2) + "\n", encoding="utf-8")
    package = {"name": args.name, "version": args.version, "description": "Gormlin runtime installer",
               "license": "MIT", "bin": {"gormlin": "bin-gormlin.js"},
               "scripts": {"postinstall": "node install.js"}, "engines": {"node": ">=18"},
               "files": ["install.js", "bin-gormlin.js", "windows-runtime.js", "targets.json", "README.md", *helpers]}
    (output / "package.json").write_text(json.dumps(package, indent=2) + "\n", encoding="utf-8")
    print(json.dumps({"package": args.name, "version": args.version, "output": str(output),
                      "targets": {key: value["status"] for key, value in targets.items()}}, indent=2))


if __name__ == "__main__":
    main()
