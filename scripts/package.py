"""Package a verified native plugin with pinned offline reference data and source."""
import argparse
import datetime
import hashlib
import json
import pathlib
import re
import shutil
import subprocess
import zipfile


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--bank-dir", required=True, type=pathlib.Path)
    parser.add_argument("--library", required=True, type=pathlib.Path)
    parser.add_argument("--go", default="go")
    parser.add_argument("--reference-tool", type=pathlib.Path)
    args = parser.parse_args()
    root = pathlib.Path(__file__).resolve().parent.parent
    staging = root / "dist" / ("package-" + datetime.datetime.now(datetime.timezone(datetime.timedelta(hours=8))).strftime("%Y%m%d-%H%M%S"))
    staging.mkdir(parents=True, exist_ok=False)
    package = staging / "cpa-model-detector"
    package.mkdir()
    shutil.copy2(args.library, package / ("cpa-model-detector" + args.library.suffix))
    if args.reference_tool:
        shutil.copy2(args.reference_tool, package / "cpa-model-detector-reference")
    for name in ("README.md", "config.example.yaml", "LICENSE", "THIRD_PARTY_NOTICES.md", "VERIFICATION.md", "DEPLOYMENT.md", "CHANGELOG.md", "reference.lock.json"):
        shutil.copy2(root / name, package / name)
    reference = package / "reference"
    reference.mkdir()
    lock = json.loads((root / "reference.lock.json").read_text(encoding="utf-8"))
    actual_hash = hashlib.sha256((args.bank_dir / "shared_detector.bin").read_bytes()).hexdigest()
    if actual_hash != lock["detector_sha256"]:
        raise SystemExit("Reference hash does not match reference.lock.json")
    bank = json.loads((args.bank_dir / "unified_bank.json").read_text(encoding="utf-8"))
    fields = ("id", "display_name", "family", "family_name", "response_count")
    compact = {"built_at": bank["built_at"], "models": [{k: v[k] for k in fields if k in v} for v in bank["models"]]}
    (reference / "unified_bank.json").write_text(json.dumps(compact, ensure_ascii=False), encoding="utf-8")
    shutil.copy2(args.bank_dir / "shared_detector.bin", reference / "shared_detector.bin")
    if (args.bank_dir / "fixture.json").is_file():
        shutil.copy2(args.bank_dir / "fixture.json", reference / "fixture.json")
    if (args.bank_dir / "LICENSE").is_file():
        shutil.copy2(args.bank_dir / "LICENSE", reference / "LICENSE")
    provenance = {"source": "https://github.com/Ikaleio/lm-detector", "commit": "643587185bf9c54b0c94ec6b2bed600f764177ec", "built_at": bank["built_at"], "model_count": len(bank["models"]), "metadata_note": "unified_bank.json contains the unmodified ordered SDK model metadata and built_at; unused raw reference statistics are omitted", "detector_sha256": hashlib.sha256((reference / "shared_detector.bin").read_bytes()).hexdigest()}
    (reference / "PROVENANCE.json").write_text(json.dumps(provenance, indent=2), encoding="utf-8")
    licenses = package / "licenses"
    licenses.mkdir()
    modules = subprocess.check_output([args.go, "list", "-deps", "-json", "./cmd/preview", "gopkg.in/yaml.v3"], cwd=root, text=True, encoding="utf-8")
    decoder, index = json.JSONDecoder(), 0
    seen_modules = set()
    while index < len(modules):
        while index < len(modules) and modules[index].isspace():
            index += 1
        if index == len(modules):
            break
        item, index = decoder.raw_decode(modules, index)
        item = item.get("Module") or {}
        if not item.get("Dir") or item.get("Path") in seen_modules:
            continue
        seen_modules.add(item["Path"])
        moddir = pathlib.Path(item["Dir"])
        for path in moddir.iterdir():
            if path.is_file() and (path.name.upper().startswith("LICENSE") or path.name.upper() in ("COPYING", "NOTICE")):
                name = re.sub(r"[^a-zA-Z0-9._-]", "_", item["Path"]) + "-" + path.name
                shutil.copy2(path, licenses / name)
                if item["Path"].endswith("lm-detector/sdk/go") and path.name == "LICENSE":
                    shutil.copy2(path, reference / "LICENSE")
    extra_licenses = root / "licenses"
    if extra_licenses.is_dir():
        for license_file in extra_licenses.iterdir():
            if license_file.is_file():
                shutil.copy2(license_file, licenses / license_file.name)
    goroot = pathlib.Path(subprocess.check_output([args.go, "env", "GOROOT"], cwd=root, text=True, encoding="utf-8").strip())
    shutil.copy2(goroot / "LICENSE", licenses / "Go-LICENSE")
    source = package / "source.zip"
    files = subprocess.check_output(["git", "ls-files", "-z"], cwd=root).decode().split("\0")
    with zipfile.ZipFile(source, "w", zipfile.ZIP_DEFLATED) as archive:
        for name in files:
            if name and (root / name).is_file():
                archive.write(root / name, "cpa-model-detector/" + name)
    manifest = {str(p.relative_to(package)).replace("\\", "/"): hashlib.sha256(p.read_bytes()).hexdigest() for p in package.rglob("*") if p.is_file()}
    (package / "SHA256SUMS.json").write_text(json.dumps(manifest, indent=2), encoding="utf-8")
    target = root / "dist" / "cpa-model-detector-0.1.9-linux-amd64.zip"
    with zipfile.ZipFile(target, "w", zipfile.ZIP_DEFLATED, compresslevel=9) as archive:
        for path in package.rglob("*"):
            if path.is_file():
                archive.write(path, str(path.relative_to(staging)))
    print(json.dumps({"package": str(target), "bytes": target.stat().st_size, "sha256": hashlib.sha256(target.read_bytes()).hexdigest(), "reference_models": len(bank["models"])}))


if __name__ == "__main__":
    main()
