#!/usr/bin/env bash
# Downloads the stage-1 bootloaders that are embedded into the binary.
# Re-run this before `go build` on a fresh clone.
set -euo pipefail

cd "$(dirname "$0")/.."
DEST="internal/bootfiles/files"
mkdir -p "$DEST"

fetch() {
  local name="$1" url="$2"
  if [ -s "$DEST/$name" ]; then
    echo "  keep  $name"
    return
  fi
  echo "  get   $name"
  curl -fsSL --retry 3 -o "$DEST/$name" "$url"
}

echo "fetching bootloaders -> $DEST"
fetch ipxe.efi      "https://boot.ipxe.org/x86_64-efi/ipxe.efi"
fetch snponly.efi   "https://boot.ipxe.org/x86_64-efi/snponly.efi"
fetch ipxe-sb.efi   "https://boot.ipxe.org/x86_64-efi-sb/ipxe.efi"
fetch shimx64.efi   "https://boot.ipxe.org/shimx64.efi"
fetch undionly.kpxe "https://boot.ipxe.org/i386-pcbios/undionly.kpxe"
fetch ipxe-ia32.efi "https://boot.ipxe.org/i386-efi/ipxe.efi"
fetch ipxe-arm64.efi "https://boot.ipxe.org/arm64-efi/ipxe.efi"
fetch ipxe-arm64-sb.efi "https://boot.ipxe.org/arm64-efi-sb/ipxe.efi"
fetch wimboot       "https://github.com/ipxe/wimboot/releases/latest/download/wimboot"

echo "done. $(du -sh "$DEST" | cut -f1) total"
