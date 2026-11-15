#!/usr/bin/env python3
"""Render a reviewable Homebrew Cask from concrete release metadata."""

import argparse
import re
import sys
from urllib.parse import urlsplit


VERSION = re.compile(r"\A[0-9]+\.[0-9]+\.[0-9]+(?:[-+][0-9A-Za-z.-]+)?\Z")
SHA256 = re.compile(r"\A[0-9a-fA-F]{64}\Z")


def require_https_url(value: str, label: str) -> str:
    try:
        parsed = urlsplit(value)
    except ValueError as error:
        raise argparse.ArgumentTypeError(f"{label} must be a plain HTTPS URL") from error
    if (
        parsed.scheme != "https"
        or not parsed.hostname
        or parsed.username is not None
        or parsed.password is not None
        or any(c in value for c in chr(34) + chr(39) + chr(96) + "$\n\r\t ")
    ):
        raise argparse.ArgumentTypeError(f"{label} must be a plain HTTPS URL")
    return value


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--version", required=True)
    parser.add_argument("--url", required=True, help="Direct URL to the versioned app ZIP")
    parser.add_argument("--sha256", required=True, help="SHA-256 from the packaged ZIP")
    parser.add_argument("--homepage", required=True)
    args = parser.parse_args()

    if not VERSION.fullmatch(args.version):
        parser.error("--version must be a numeric release version, optionally with prerelease/build suffix")
    if not SHA256.fullmatch(args.sha256):
        parser.error("--sha256 must contain exactly 64 hexadecimal characters")
    try:
        url = require_https_url(args.url, "--url")
        homepage = require_https_url(args.homepage, "--homepage")
    except argparse.ArgumentTypeError as error:
        parser.error(str(error))

    # Ventura matches LSMinimumSystemVersion=13.0 in tools/macos/Gormlin-Info.plist.
    # Omit zap directives so uninstalling the app leaves ~/.gormlin untouched.
    print(
        f'''cask "gormlin" do
  version "{args.version}"
  sha256 "{args.sha256.lower()}"

  url "{url}"
  name "Gormlin"
  desc "Local agent orchestration desktop application"
  homepage "{homepage}"

  depends_on arch: :arm64
  depends_on macos: ">= :ventura"

  app "Gormlin.app"
end'''
    )
    return 0


if __name__ == "__main__":
    sys.exit(main())
