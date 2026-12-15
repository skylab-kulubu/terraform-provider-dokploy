#!/usr/bin/env bash
# skylab dalının testleri (CI ve yerel): gofmt, go vet, go test. İçe aktarma turu için OpenTofu sürüm ve zip özetiyle
# sabit indirilir; özet tutmazsa iş durur. Yerelde TOFU=/yol/tofu verilirse indirilmez.
set -euo pipefail
export LC_ALL=C
cd "$(git rev-parse --show-toplevel)"

TOFU_SURUM=1.13.11
# OpenTofu'nun imzalı SHA256SUMS listesindeki linux_amd64 zip özeti.
TOFU_OZET=3bbd03884e96daa05e11c94ae3d785ba4506d945993c636868eb9b847e3298ba

f=$(gofmt -l .)
[[ -z $f ]] || { printf 'gofmt uygulanmamış:\n%s\n' "$f" >&2; exit 1; }
go vet ./...

if [[ -z ${TOFU:-} ]]; then
  [[ $(uname -s) == Linux && $(uname -m) == x86_64 ]] || { echo "Linux amd64 dışında TOFU=/yol/tofu verin" >&2; exit 2; }
  gecici=$(mktemp -d)
  trap 'rm -rf "$gecici"' EXIT
  curl --proto '=https' --tlsv1.2 -fsSL -o "$gecici/tofu.zip" \
    "https://github.com/opentofu/opentofu/releases/download/v$TOFU_SURUM/tofu_${TOFU_SURUM}_linux_amd64.zip"
  printf '%s  %s\n' "$TOFU_OZET" "$gecici/tofu.zip" | sha256sum --check --strict
  unzip -q -o "$gecici/tofu.zip" tofu -d "$gecici"
  TOFU=$gecici/tofu
fi
"$TOFU" version

# İçe aktarma turu: OpenTofu varsayılan sağlayıcı adresini registry.opentofu.org altında arar.
TF_ACC_TERRAFORM_PATH=$TOFU TF_ACC_PROVIDER_HOST=registry.opentofu.org go test -count=1 ./...
