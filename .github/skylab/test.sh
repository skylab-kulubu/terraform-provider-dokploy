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

# İçe aktarma ve güncelleme turu: OpenTofu varsayılan sağlayıcı adresini registry.opentofu.org altında arar. Tur
# testleri OpenTofu bulunamazsa kendini atlar ve go test yine yeşil biter; bu yüzden kaynakta yazılı her tur testinin
# gerçekten geçtiği ayrıca sayılır.
cikti=$(mktemp)
trap 'rm -f "$cikti"; rm -rf "${gecici:-}"' EXIT
TF_ACC_TERRAFORM_PATH=$TOFU TF_ACC_PROVIDER_HOST=registry.opentofu.org go test -count=1 -v ./... 2>&1 | tee "$cikti"
beklenen=$(grep -hoE '^func Test(Import|Update)RoundTrip[A-Za-z0-9]+' internal/provider/*_test.go | cut -d' ' -f2 | sort)
gecen=$(sed -nE 's/^--- PASS: (Test(Import|Update)RoundTrip[A-Za-z0-9]+) .*/\1/p' "$cikti" | sort)
if [[ $(grep -c . <<<"$beklenen") -lt 12 || $beklenen != "$gecen" ]]; then
  printf 'içe aktarma ya da güncelleme turu eksik koştu\nbeklenen:\n%s\ngeçen:\n%s\n' "$beklenen" "$gecen" >&2
  exit 1
fi
printf 'içe aktarma ve güncelleme turu: %d testin hepsi geçti\n' "$(grep -c . <<<"$gecen")"
