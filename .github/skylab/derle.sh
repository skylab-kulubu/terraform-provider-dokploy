#!/usr/bin/env bash
# Sağlayıcının sürüm dosyalarını üretir: her platform için OpenTofu'nun yerel aynasının beklediği zip
# (terraform-provider-dokploy_<sürüm>_<platform>.zip, içinde terraform-provider-dokploy_v<sürüm> ve LICENSE; Apache-2.0
# ikiliyle birlikte lisans metnini de ister), manifest ve SHA256SUMS. Zip içindeki dosya zamanı son commit'in zamanıdır; aynı kaynak ve Go sürümü aynı baytları verir.
# Kullanım (Linux, GNU araçları; CI'da skylab-surum.yml): .github/skylab/derle.sh vX.Y.Z-skylab.N <çıktı dizini>
set -euo pipefail
export LC_ALL=C
[[ $# -eq 2 && $1 =~ ^v[0-9]+\.[0-9]+\.[0-9]+-skylab\.[0-9]+$ ]] || { echo "kullanım: derle.sh vX.Y.Z-skylab.N <dizin>" >&2; exit 2; }
cd "$(git rev-parse --show-toplevel)"
surum=${1#v}
cikti=$(mkdir -p "$2" && cd "$2" && pwd)
zaman=$(git log -1 --format=%ct)
ad=terraform-provider-dokploy
for p in linux_amd64 linux_arm64 darwin_arm64; do
  d=$(mktemp -d)
  CGO_ENABLED=0 GOOS=${p%_*} GOARCH=${p#*_} go build -trimpath -ldflags "-s -w -X main.version=$surum" \
    -o "$d/${ad}_v$surum" .
  cp LICENSE "$d/LICENSE"
  chmod 0644 "$d/LICENSE"
  touch -d "@$zaman" "$d/${ad}_v$surum" "$d/LICENSE"
  (cd "$d" && TZ=UTC zip -X -q "$cikti/${ad}_${surum}_$p.zip" "${ad}_v$surum" LICENSE)
  rm -rf "$d"
done
cp terraform-registry-manifest.json "$cikti/${ad}_${surum}_manifest.json"
(cd "$cikti" && sha256sum "${ad}_${surum}"_*.zip "${ad}_${surum}_manifest.json" >"${ad}_${surum}_SHA256SUMS")
cat "$cikti/${ad}_${surum}_SHA256SUMS"
