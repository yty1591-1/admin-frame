"""把各镜像 digest 文件收成 dist/images.json。缺任何一个即失败。"""

import json
import pathlib
import sys

EXPECTED = (
    "admin-api",
    "biz-api",
    "c-api",
    "worker",
    "robot-tunnel",
    "migrate",
    "web-admin",
    "web-biz",
    "web-config",
)


def main() -> int:
    root = pathlib.Path("dist/images")
    images = {}
    for name in EXPECTED:
        path = root / f"{name}.digest"
        digest = path.read_text(encoding="utf-8").strip() if path.is_file() else ""
        if len(digest) != 71 or not digest.startswith("sha256:"):
            print(f"ERROR: {name} digest 缺失或非法", file=sys.stderr)
            return 1
        images[name] = digest
    out = pathlib.Path("dist/images.json")
    out.write_text(json.dumps(images, indent=2) + "\n", encoding="utf-8")
    print(out.read_text(encoding="utf-8"))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
