"""Stamp the staged unsigned launcher with the pinned CEF resource utility."""

import sys
from pathlib import Path
import xml.etree.ElementTree as ET

ASSEMBLY = "urn:schemas-microsoft-com:asm.v1"
V3 = "urn:schemas-microsoft-com:asm.v3"
APP = "{%s}application" % V3


def merge_manifest(original, application):
    # Keep the SDK's dependency on Common Controls, compatibility metadata,
    # and startup privileges. Add our own WindowsSettings (longPathAware).
    ET.register_namespace("", ASSEMBLY)
    ET.register_namespace("asmv3", V3)
    root = ET.fromstring(original)
    wanted = ET.fromstring(application).find(APP)
    if root.tag != "{%s}assembly" % ASSEMBLY or wanted is None:
        raise ValueError("Unexpected bootstrap or application manifest")
    if root.find(APP) is not None:
        raise ValueError("CEF has its own application settings; review how to merge them")
    root.append(wanted)
    return ET.tostring(root, encoding="utf-8", xml_declaration=True)


def main(tool, target, icon, manifest, version):
    sys.path.insert(0, str(Path(tool).parent))
    import embed_resource as cef

    def only(resources, kind, name=None):
        found = [key for key in resources if key[0] == kind and (name is None or key[1] == name)]
        if len(found) != 1:
            raise ValueError(f"Expected one CEF resource: type={kind}, id={name}, got={found}")
        return found[0]

    resources = cef._Windows().resources(target)
    icon_id = only(resources, 14)[1]  # existing RT_GROUP_ICON
    cef.replace_icon(target, icon_id, Path(icon).read_bytes())
    numeric = version.split("-")[0].split("+")[0].removeprefix("v").split(".")
    if len(numeric) != 3 or any(not p.isascii() or not p.isdecimal() for p in numeric):
        raise ValueError(f"Unexpected build version: {version!r}")
    fixed = ".".join(numeric + ["0"])
    cef.update_version_info(target, strings={
        "FileDescription": "Gormlin",
        "ProductName": "Gormlin",
        "OriginalFilename": "gormlin.exe",
        "InternalName": "gormlin",
        "FileVersion": version,
        "ProductVersion": version,
    }, file_version=fixed, product_version=fixed)
    # The utility has no manifest CLI subcommand. Use its same pinned
    # verified transaction to update only the existing RT_MANIFEST resource,
    # rather than replacing the whole resource section or losing CEF resources.
    def final_resources(before):
        key = only(before, 24, 1)
        updated = merge_manifest(before[key], Path(manifest).read_bytes())
        required = (b"longPathAware", b"asInvoker", b"Microsoft.Windows.Common-Controls",
                    b"8e0f7a12-bfb3-4fe8-b9a5-48fd50a15a9a")
        if not all(fragment in updated for fragment in required):
            raise ValueError("Merged launcher manifest lost a required policy")
        # The Win32 tray loads resource 1. Keep CEF's existing ID too.
        group = only(before, 14, icon_id)
        return {key: updated, (14, 1, group[2]): before[group]}

    cef._transaction(target, final_resources)
    print(f"Bootstrap resources verified: {target}")


if __name__ == "__main__":
    main(*sys.argv[1:])
