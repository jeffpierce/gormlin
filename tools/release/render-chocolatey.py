#!/usr/bin/env python3
"""Render a private Chocolatey package folder from exact release metadata."""
import argparse
import hashlib
import json
import re
import shutil
from pathlib import Path
from windows_release import copy_runtime_helpers

ROOT = Path(__file__).resolve().parents[2]
TEMPLATE = ROOT / "tools" / "release" / "chocolatey"
SEMVER = re.compile(r"^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--id", required=True, help="Exact Chocolatey package ID")
    parser.add_argument("--version", required=True)
    parser.add_argument("--build-version", required=True)
    parser.add_argument("--url", required=True, help="Published HTTPS artifact URL")
    parser.add_argument("--sha256", required=True)
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    if not SEMVER.fullmatch(args.version):
        parser.error("--version must be explicit SemVer")
    if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._-]{1,99}", args.id):
        parser.error("--id is not a valid Chocolatey package identifier")
    if not args.url.startswith("https://") or not re.fullmatch(r"[a-fA-F0-9]{64}", args.sha256):
        parser.error("--url must be HTTPS and --sha256 must contain 64 hex digits")
    if not args.build_version.strip():
        parser.error("--build-version is required")
    output = args.output.resolve()
    if output.exists() and any(output.iterdir()):
        parser.error(f"refusing to overwrite non-empty output directory: {output}")
    output.mkdir(parents=True, exist_ok=True)
    tools = output / "tools"
    tools.mkdir(exist_ok=True)
    for name in ("chocolateyInstall.ps1", "chocolateyUninstall.ps1", "gormlin-launcher.cs", "build-launcher.ps1"):
        shutil.copy2(TEMPLATE / name, tools / name)
    copy_runtime_helpers(tools)
    launcher_hash = hashlib.sha256((TEMPLATE / "gormlin-launcher.cs").read_bytes()).hexdigest()
    command = (TEMPLATE / "gormlin.cmd").read_text(encoding="utf-8")
    (tools / "gormlin.cmd").write_text(command.replace("@@LAUNCHER_SHA256@@", launcher_hash), encoding="utf-8")
    shutil.copy2(ROOT / "tools" / "release" / "README.md", output / "README.md")
    meta = {"schema": 1, "id": args.id, "version": args.version,
            "buildVersion": args.build_version, "artifactUrl": args.url,
            "sha256": args.sha256.lower(), "launcherSourceSha256": launcher_hash}
    (tools / "gormlin-package.json").write_text(json.dumps(meta, indent=2) + "\n", encoding="utf-8")
    nuspec = f"""<?xml version="1.0" encoding="utf-8"?>
<package xmlns="http://schemas.microsoft.com/packaging/2015/06/nuspec.xsd">
  <metadata><id>{args.id}</id><version>{args.version}</version><title>Gormlin</title>
    <authors>Gormlin</authors><description>Gormlin desktop application runtime installer.</description>
    <license type="expression">MIT</license><requireLicenseAcceptance>false</requireLicenseAcceptance>
    <tags>gormlin desktop</tags>
  </metadata>
</package>
"""
    (output / f"{args.id}.nuspec").write_text(nuspec, encoding="utf-8")
    print(json.dumps({**meta, "output": str(output)}, indent=2))


if __name__ == "__main__":
    main()
