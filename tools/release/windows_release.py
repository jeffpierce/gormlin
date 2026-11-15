"""Single list of sibling dependencies shipped with the Windows stage entrypoint."""
import shutil
from pathlib import Path

SOURCES = Path(__file__).resolve().parent
RUNTIME_FILES = (
    "windows-stage-update.ps1",
    "windows-runtime-paths.ps1",
    "windows-runtime-payload.ps1",
    "windows-runtime-selection.ps1",
)


def copy_runtime_helpers(output):
    for name in RUNTIME_FILES:
        shutil.copy2(SOURCES / name, output / name)
    return list(RUNTIME_FILES)
