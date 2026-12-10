# Реліз Oxide Film: що, як і чому

## Артефакти релізу

| Артефакт | Що це | Для кого |
|---|---|---|
| `oxide_film-<ver>-windows-x64-portable.zip` | Готова папка застосунку (`oxide_film.exe` + DLL), запускається без встановлення | Будь-хто на Windows, одразу працює, нічого довіряти/встановлювати не треба |
| `oxide_film-<ver>-windows-x64.msix` | Пакет MSIX, підписаний сертифікатом `CN=Oxide` | Встановлення як програми Windows (меню «Пуск», чисте видалення), **і саме цей файл завантажує in-app OTA-оновлення** |
| `oxide_film-codesigning.cer` | Публічна частина сертифіката підпису MSIX (якщо CI генерував ефемерний) | Один раз імпортувати у «Trusted People», щоб Windows дозволила поставити MSIX |
| `oxide_film-<ver>-android.apk` | Універсальний release APK | Android (sideload / OTA-оновлення) |
| `update.json` | Маніфест оновлень для застосунку (URL + SHA-256 кожного артефакту) | In-app updater; комітиться у гілку `dev`, бо саме звідти його читає застосунок |

### Чому MSIX, а не MSI (і не лише exe)

- **EXE окремо не працює**: Windows-збірка Flutter — це `exe` + ~20 DLL
  (`libmpv`, `flutter_windows.dll`, плагіни). Окремий exe без DLL не стартує,
  тому «exe» у релізі = portable ZIP з усією папкою.
- **MSIX** — нативний установник Windows 10/11: підпис, чисте
  встановлення/видалення, оновлення поверх попередньої версії, готовність до
  Microsoft Store. Існуючий OTA-апдейтер застосунку завантажує саме MSIX
  (розширення `.msix` в `update_service.dart`) і відкриває його системним
  інсталятором — для MSI довелося б міняти шлях оновлення і тримати два
  інсталятори.
- **MSI не робимо**: він дублює MSIX, вимагає WiX-харвесту DLL-окруження
  (крихко на кожній зміні плагінів) і не дає нічого, чого немає в MSIX, для
  цієї аудиторії. Якщо з'явиться вимога групових політик/керування
  розгортанням — MSI додається окремим job поверх тієї самої папки збірки.

Решта чесно: MSIX з самопідписаним сертифікатом Windows встановить лише після
імпорту `.cer` у Trusted People (адмін). Portable ZIP такої довіри не вимагає.

## Одноразове налаштування підписів (секрети репозиторію)

Без секретів CI працює, але з обмеженнями (див. нижче). Щоб релізи були
стабільними, задайте в **Settings → Secrets and variables → Actions**:

### Android keystore

```bash
keytool -genkeypair -v -keystore upload-keystore.jks -alias oxide_film \
  -keyalg RSA -keysize 2048 -validity 10000
base64 -w0 upload-keystore.jks   # → ANDROID_KEYSTORE_BASE64
```

Секрети: `ANDROID_KEYSTORE_BASE64`, `ANDROID_KEY_ALIAS`, `ANDROID_KEY_PASSWORD`,
`ANDROID_STORE_PASSWORD`. Без них APK debug-підписаний: встановлюється, але
майбутній правильно підписаний білд його **не оновить** (треба видаляти вручну).
Ключ зберігайте офлайн — втрата = нова ідентичність підпису назавжди.

### MSIX certificate (CN=Oxide)

```powershell
$cert = New-SelfSignedCertificate -Type Custom -Subject "CN=Oxide" `
  -KeyUsage DigitalSignature -CertStoreLocation "Cert:\CurrentUser\My" `
  -TextExtension @("2.5.29.37={text}1.3.6.1.5.5.7.3.3","2.5.29.19={text}")
Export-PfxCertificate -Cert $cert -FilePath oxide-fleet.pfx `
  -Password (ConvertTo-SecureString '<PASSWORD>' -AsPlainText -Force)
[Convert]::ToBase64String([IO.File]::ReadAllBytes('oxide-fleet.pfx'))
# → MSIX_CERT_PFX_BASE64, пароль → MSIX_CERT_PASSWORD
```

Без секрету CI генерує **ефемерний** сертифікат на кожен реліз: MSIX встане
після довіри до `.cer` з цього релізу, але наступний реліз з іншим
сертифікатом може не оновити встановлену копію поверх. Для стабільного OTA
задайте секрет один раз і не губіть ключ.

## Як вирізати реліз

1. Підніміть версію в трьох місцях узгоджено:
   - `frontend/pubspec.yaml`: `version: <name>+<code>` (наприклад `2026.12.10+3`)
     і `msix_config.msix_version: <name>.<code>`;
   - `frontend/assets/version.json`: `versionName`/`versionCode` ті самі.
2. Закомітьте в `dev`, дочекайтеся зеленого CI.
3. Тегніть і запуште:
   ```bash
   git tag v2026.12.10
   git push origin v2026.12.10
   ```
   Тег — лише ім'я версії (`v2026.12.10`); build number береться зі
   `pubspec.yaml`. Workflow `.github/workflows/release.yml` збере
   Windows + Android, порахує SHA-256, створить GitHub Release з усіма
   артефактами і `update.json`, та закомітить свіжий `update.json` у `dev`
   (звідти його читає in-app updater).
4. Ручний запуск (**Actions → Release → Run workflow**) робить те саме з
   версією з `pubspec.yaml` і створює тег автоматично.

## Перевірка перед публікацією

- [ ] `flutter analyze` і `flutter test` зелені (CI це робить на push).
- [ ] Portable ZIP: розпакувати в чисту папку, `oxide_film.exe` стартує.
- [ ] MSIX: імпортувати `.cer` у Trusted People (адмін), встановити, запустити.
- [ ] APK: встановити на телефон/емулятор, оновлення поверх попередньої версії.
- [ ] In-app updater: після релізу `update.json` у `dev` має нові `url`/`sha256`;
      стара версія застосунку пропонує оновлення і завантажує цілий файл
      (SHA-256 звіряється в `UpdateService.downloadUpdate`, розбіжність = відмова).

## Відомі обмеження

- MSIX — x64 only (така збірка Windows runner'а).
- Android — один universal APK (без split-ABI): більший файл, зате один
  артефакт для OTA.
- `update.json` читається з гілки `dev` (immutable ref помилки в коді не
  уникає; цілісність тримається на обов'язковому SHA-256 артефакту).
