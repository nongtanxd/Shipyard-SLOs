#!/usr/bin/env python3
"""fw-build: build + test the STM32 oscilloscope firmware and write a release bundle.

Usage: fw_build.py <source-dir> <out-dir>
  <source-dir>  a checkout of pmipheta/project-mad (read-only is fine)
  <out-dir>     receives oscilloscope.elf/.bin/.map, build.log, tests.log, manifest.json

Optional env: FW_REPO, FW_BRANCH, FW_COMMIT, FW_COMMIT_MSG (otherwise read from git).
Exit code: 0 if the firmware built. Test failures are recorded in manifest.json rather
than failing the run, so a red build is still published and visible. 1 if compile/link fails.
"""
import concurrent.futures
import datetime
import hashlib
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

CC = "arm-none-eabi-gcc"
# Same flags as the CubeIDE Debug configuration, so CI builds what the team flashes.
FLAGS = ["-mcpu=cortex-m7", "-mthumb", "-mfpu=fpv5-d16", "-mfloat-abi=hard", "-std=gnu11",
         "-DDEBUG", "-DUSE_HAL_DRIVER", "-DSTM32F767xx", "-O0", "-g3",
         "-ffunction-sections", "-fdata-sections", "-Wall", "-Wextra", "--specs=nano.specs"]
INCLUDES = ["Core/Inc", "Core/Inc/ILI9341", "Core/Src/ILI9341",
            "Drivers/STM32F7xx_HAL_Driver/Inc", "Drivers/STM32F7xx_HAL_Driver/Inc/Legacy",
            "Drivers/CMSIS/Device/ST/STM32F7xx/Include", "Drivers/CMSIS/Include",
            "ThirdParty/FreeRTOS/Source/include",
            "ThirdParty/FreeRTOS/Source/portable/GCC/ARM_CM7/r0p1"]


def git(src: Path, *args: str) -> str:
    # safe.directory: the mounted checkout is owned by another uid, which git refuses by default.
    r = subprocess.run(["git", "-c", "safe.directory=*", "-C", str(src), *args], capture_output=True, text=True)
    return r.stdout.strip() if r.returncode == 0 else ""


def sources(root: Path) -> list[Path]:
    fr = root / "ThirdParty/FreeRTOS/Source"
    return (sorted((root / "Core/Src").rglob("*.c"))
            + sorted((root / "Drivers/STM32F7xx_HAL_Driver/Src").glob("*.c"))
            + sorted(fr.glob("*.c"))
            + [fr / "portable/GCC/ARM_CM7/r0p1/port.c", fr / "portable/MemMang/heap_4.c"]
            + sorted((root / "Core/Startup").glob("*.s")))


def build(root: Path, out: Path) -> dict:
    flags = FLAGS + [f"-I{root / i}" for i in INCLUDES]
    objdir = root / "obj"
    objdir.mkdir()
    srcs = sources(root)
    print(f"==> compiling {len(srcs)} files", flush=True)

    def compile_one(src: Path):
        obj = objdir / (str(src.relative_to(root)).replace(os.sep, "_").replace("/", "_") + ".o")
        p = subprocess.run([CC, *flags, "-c", str(src), "-o", str(obj)], capture_output=True, text=True)
        return src, obj, p

    with concurrent.futures.ThreadPoolExecutor(max_workers=os.cpu_count() or 4) as pool:
        results = list(pool.map(compile_one, srcs))
    log = "".join(p.stdout + p.stderr for _, _, p in results)
    failed = [s for s, _, p in results if p.returncode]

    if not failed:
        print("==> linking", flush=True)
        elf = out / "oscilloscope.elf"
        p = subprocess.run([CC, *flags, *[str(o) for _, o, _ in results],
                            f"-T{root / 'STM32F767ZITX_FLASH.ld'}", "--specs=nosys.specs",
                            "-Wl,--gc-sections", f"-Wl,-Map={out / 'oscilloscope.map'}",
                            "-u", "_printf_float", "-Wl,--start-group", "-lc", "-lm",
                            "-Wl,--end-group", "-o", str(elf)], capture_output=True, text=True)
        log += p.stdout + p.stderr
        if p.returncode:
            failed = ["<link>"]
    (out / "build.log").write_text(log)
    if failed:
        print(f"==> build failed ({', '.join(map(str, failed[:5]))}):\n" + log[-4000:])
        sys.exit(1)

    subprocess.run(["arm-none-eabi-objcopy", "-O", "binary", str(elf), str(out / "oscilloscope.bin")], check=True)
    size_out = subprocess.run(["arm-none-eabi-size", str(elf)], capture_output=True, text=True, check=True).stdout
    text, data, bss = (int(x) for x in size_out.splitlines()[-1].split()[:3])
    warnings = log.count("warning:")
    print(f"==> size: text={text} data={data} bss={bss}  warnings={warnings}", flush=True)
    return {"size": {"text": text, "data": data, "bss": bss,
                     "flash_bytes": text + data, "ram_bytes": data + bss},
            "warnings": warnings}


def run_tests(root: Path, out: Path) -> dict:
    """Run the repo's own host test runner and parse its PASS/FAIL lines."""
    print("==> running host tests", flush=True)
    p = subprocess.run([sys.executable, "tests/run_all.py"], cwd=root, capture_output=True, text=True)
    log = p.stdout + p.stderr
    (out / "tests.log").write_text(log)
    print(log)
    suites = [{"name": m.group(2), "passed": m.group(1) == "PASS"}
              for m in re.finditer(r"^(PASS|FAIL) (\S+)", log, re.M)]
    return {"passed": sum(s["passed"] for s in suites), "total": len(suites), "suites": suites}


def main() -> None:
    if len(sys.argv) != 3:
        sys.exit(__doc__)
    src, out = Path(sys.argv[1]).resolve(), Path(sys.argv[2]).resolve()
    out.mkdir(parents=True, exist_ok=True)

    with tempfile.TemporaryDirectory() as tmp:
        # Private copy, so the tests' scratch files never touch the caller's checkout.
        root = Path(tmp) / "src"
        shutil.copytree(src, root, ignore=shutil.ignore_patterns(".git", "Debug", "Release"))
        result = build(root, out)
        tests = run_tests(root, out)

    fw = (out / "oscilloscope.bin").read_bytes()
    toolchain = subprocess.run([CC, "--version"], capture_output=True, text=True).stdout.splitlines()[0]
    manifest = {
        "repo": os.environ.get("FW_REPO", "pmipheta/project-mad"),
        "branch": os.environ.get("FW_BRANCH") or git(src, "rev-parse", "--abbrev-ref", "HEAD"),
        "commit": os.environ.get("FW_COMMIT") or git(src, "rev-parse", "HEAD"),
        "commit_message": os.environ.get("FW_COMMIT_MSG") or git(src, "log", "-1", "--format=%s"),
        "built_at": datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "toolchain": toolchain,
        "warnings": result["warnings"],
        "tests": tests,
        "size": result["size"],
        "firmware": {"file": "oscilloscope.bin", "bytes": len(fw),
                     "sha256": hashlib.sha256(fw).hexdigest()},
    }
    (out / "manifest.json").write_text(json.dumps(manifest, indent=2))
    print(f"==> done: {tests['passed']}/{tests['total']} test suites passed, "
          f"firmware {len(fw)} bytes, sha256 {manifest['firmware']['sha256']}")


if __name__ == "__main__":
    main()
