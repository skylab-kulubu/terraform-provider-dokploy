# skylab dalı

Bu çatal, [ahmedali6/terraform-provider-dokploy](https://github.com/ahmedali6/terraform-provider-dokploy)
sağlayıcısının SKY LAB kulübünün kullandığı kopyasıdır. Dokploy ayarları OpenTofu ile kod olarak yönetilirken var
olan uygulamaların içe aktarılması (import) değişiklik planlamamalı; asıl projenin 0.8.0 sürümü bunu sağlamıyor.

- `main`: asıl projenin `main` dalının aynısı; burada değişiklik yapılmaz.
- Düzeltme dalları (`fix/…`, `feat/…`, `test/…`): her biri asıl projeye ayrı bir PR olarak önerilir.
- `skylab` (varsayılan dal): asıl projenin `main`'i ile bütün düzeltme dallarının birleşimi ve bu dalın kendi test ve
  sürüm iş akışları (`.github/workflows/skylab-*.yml`, `.github/skylab/`). Değişiklik yalnız PR ile girer; düzeltme
  dalları ve asıl projenin yenilikleri geçmişleriyle (merge commit) alınır. Sürümler yalnız bu daldan çıkar.

Düzeltmeler asıl projeye girdikçe ilgili dal buradan kalkar; hepsi girdiğinde kullanım asıl projenin sürümüne döner.

## Sürüm

Actions → "SKY LAB sürümü" → skylab dalı, sürüm `vX.Y.Z-skylab.N`. İş testleri koşar, zip'leri bir kez derler,
GitHub artifact attestation ile imzalar ve GitHub Release'e koyar. Sağlayıcının kaynak adresi bu sürümlerde
`skylab-kulubu/dokploy`'dur (OpenTofu yalnız yerel aynadan kurar). Doğrulama komutu iş akışının başındadır.

## Testler

`.github/skylab/test.sh`: gofmt, go vet, go test ve sahte Dokploy API'siyle içe aktarma turu
(`internal/provider/import_zero_diff_test.go`) ile güncelleme turu (`internal/provider/update_round_trip_test.go`).
Yerelde OpenTofu yolu verilir: `TOFU=/yol/tofu .github/skylab/test.sh`.
